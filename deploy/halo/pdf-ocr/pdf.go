package main

import (
	"bytes"
	"context"
	"errors"
	"image/jpeg"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
)

type document struct {
	Content  string       `json:"page_content"`
	Metadata pageMetadata `json:"metadata"`
}

type pageMetadata struct {
	Page       int    `json:"page"`
	PageLabel  string `json:"page_label"`
	TotalPages int    `json:"total_pages"`
}

func extractPDF(ctx context.Context, path string, vision *visionClient) ([]document, int, int, error) {
	info, err := runTool(ctx, 1<<20, "pdfinfo", path)
	if err != nil {
		return nil, 0, 0, &requestError{http.StatusUnprocessableEntity, "Cannot open PDF; it may be damaged or password-protected"}
	}
	count := pageCount(string(info))
	if count == 0 {
		return nil, 0, 0, &requestError{http.StatusUnprocessableEntity, "PDF has no pages"}
	}
	text, err := runTool(ctx, 32<<20, "pdftotext", "-enc", "UTF-8", path, "-")
	if err != nil {
		return nil, count, 0, &requestError{http.StatusUnprocessableEntity, "Cannot extract the PDF text layer"}
	}
	pages := strings.Split(string(text), "\f")
	if len(pages) == count+1 && strings.TrimSpace(pages[count]) == "" {
		pages = pages[:count]
	}
	if len(pages) != count {
		return nil, count, 0, &requestError{http.StatusUnprocessableEntity, "Could not match extracted text to PDF page numbers"}
	}

	var documents []document
	ocrPages := 0
	for index, page := range pages {
		label := strconv.Itoa(index + 1)
		content := strings.TrimSpace(page)
		if content == "" {
			var usedVision bool
			content, usedVision, err = scanPage(ctx, path, label, vision)
			if err != nil {
				status := http.StatusBadGateway
				var expected *requestError
				if errors.As(err, &expected) {
					status = expected.status
				}
				return nil, count, ocrPages, pageError(status, index+1, err)
			}
			if usedVision {
				ocrPages++
			}
		}
		if content != "" {
			documents = append(documents, document{
				Content:  content,
				Metadata: pageMetadata{Page: index, PageLabel: label, TotalPages: count},
			})
		}
	}
	if len(documents) == 0 {
		return nil, count, ocrPages, &requestError{http.StatusUnprocessableEntity, "PDF contains no readable text"}
	}
	return documents, count, ocrPages, nil
}

func pageCount(info string) int {
	for _, line := range strings.Split(info, "\n") {
		if value, ok := strings.CutPrefix(line, "Pages:"); ok {
			count, err := strconv.Atoi(strings.TrimSpace(value))
			if err == nil && count > 0 {
				return count
			}
			break
		}
	}
	return 0
}

func scanPage(ctx context.Context, path, page string, vision *visionClient) (string, bool, error) {
	data, err := runTool(ctx, 8<<20, "pdftoppm", "-f", page, "-l", page, "-singlefile",
		"-scale-to", "2200", "-jpeg", "-jpegopt", "quality=90", path)
	if err != nil {
		return "", false, &requestError{http.StatusUnprocessableEntity, "Cannot render scanned page"}
	}
	blank, err := isBlankPage(data)
	if err != nil {
		return "", false, &requestError{http.StatusUnprocessableEntity, "Cannot decode rendered page"}
	}
	if blank {
		return "", false, nil
	}
	if vision == nil {
		return "", false, &requestError{http.StatusServiceUnavailable, "Vision OCR is not configured; set OCR_API_BASE_URL and OCR_MODEL"}
	}
	text, err := vision.transcribe(ctx, data)
	return text, true, err
}

func isBlankPage(data []byte) (bool, error) {
	page, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return false, err
	}
	bounds := page.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			red, green, blue, _ := page.At(x, y).RGBA()
			if red < 247*257 || green < 247*257 || blue < 247*257 {
				return false, nil
			}
		}
	}
	return true, nil
}

type limitedOutput struct {
	bytes.Buffer
	max int
}

func (b *limitedOutput) Write(data []byte) (int, error) {
	if len(data) > b.max-b.Len() {
		return 0, errors.New("PDF tool output exceeds limit")
	}
	return b.Buffer.Write(data)
}

func runTool(ctx context.Context, limit int, tool string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, tool, args...)
	output := &limitedOutput{max: limit}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}
