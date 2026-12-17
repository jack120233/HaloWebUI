package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	maxPDFSize = 100 << 20 // Match the reverse proxy's upload limit.
	jobTimeout = 10 * time.Minute
	formatJSON = "application/json"
)

type server struct {
	token  string
	vision *visionClient
	slot   chan struct{}
}

type requestError struct {
	status  int
	message string
}

func (e *requestError) Error() string { return e.message }

func main() {
	token := os.Getenv("HALO_PDF_OCR_TOKEN")
	if token == "" {
		log.Fatal("HALO_PDF_OCR_TOKEN is required")
	}
	vision, err := newVisionClient(visionOptions{
		BaseURL:         os.Getenv("OCR_API_BASE_URL"),
		APIKey:          os.Getenv("OCR_API_KEY"),
		Model:           os.Getenv("OCR_MODEL"),
		ReasoningEffort: os.Getenv("OCR_REASONING_EFFORT"),
		Thinking:        os.Getenv("OCR_THINKING"),
	})
	if err != nil {
		log.Printf("Vision OCR unavailable: %v", err)
	} else {
		log.Print("Vision OCR configured")
	}
	adapter := &server{token: token, vision: vision, slot: make(chan struct{}, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /process", adapter.process)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", formatJSON)
		_ = json.NewEncoder(w).Encode(map[string]bool{"status": true, "ocr_configured": vision != nil})
	})
	httpServer := &http.Server{
		Addr:              ":8080",
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       jobTimeout,
		IdleTimeout:       30 * time.Second,
	}
	log.Fatal(httpServer.ListenAndServe())
}

func (s *server) process(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+s.token)) != 1 {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if r.ContentLength > maxPDFSize {
		http.Error(w, "PDF exceeds 100 MiB", http.StatusRequestEntityTooLarge)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), jobTimeout)
	defer cancel()
	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	case <-ctx.Done():
		http.Error(w, "PDF processing queue timed out", http.StatusServiceUnavailable)
		return
	}

	dir, err := os.MkdirTemp("", "pdf-ocr-")
	if err != nil {
		http.Error(w, "Could not allocate PDF workspace", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "input.pdf")
	if err := savePDF(path, http.MaxBytesReader(w, r.Body, maxPDFSize)); err != nil {
		var sizeError *http.MaxBytesError
		if errors.As(err, &sizeError) {
			http.Error(w, "PDF exceeds 100 MiB", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Could not receive PDF", http.StatusBadRequest)
		return
	}

	documents, count, ocrPages, err := extractPDF(ctx, path, s.vision)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			http.Error(w, "PDF processing timed out", http.StatusGatewayTimeout)
			return
		}
		status := http.StatusInternalServerError
		var expected *requestError
		if errors.As(err, &expected) {
			status = expected.status
		}
		log.Printf("PDF extraction failed: %v", err)
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", formatJSON)
	if err := json.NewEncoder(w).Encode(documents); err == nil {
		log.Printf("PDF extracted: %d pages, %d vision calls", count, ocrPages)
	}
}

func savePDF(path string, body io.Reader) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(file, body)
	return errors.Join(copyErr, file.Close())
}

func pageError(status, page int, err error) error {
	return &requestError{status, fmt.Sprintf("PDF page %d: %s", page, strings.TrimSpace(err.Error()))}
}
