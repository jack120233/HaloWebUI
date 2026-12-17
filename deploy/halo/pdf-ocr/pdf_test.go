package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPDFRoutesTextAndScansByPage(t *testing.T) {
	for _, tool := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is required; run this test in the adapter runtime image", tool)
		}
	}

	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
		}
		var request struct {
			Model    string          `json:"model"`
			Messages []visionMessage `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.Model != "test-vision" || len(request.Messages) != 1 {
			t.Errorf("unexpected vision completion payload: %v", err)
			http.Error(w, "Bad payload", http.StatusBadRequest)
			return
		}
		parts := request.Messages[0].Content
		if len(parts) != 2 || parts[1].Image == nil || !strings.HasPrefix(parts[1].Image.URL, "data:image/jpeg;base64,") {
			t.Error("vision request is missing a rendered JPEG page")
		}
		_, _ = fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":"recognized scan"}}]}`)
	}))
	defer provider.Close()
	vision, err := newVisionClient(visionOptions{
		BaseURL: provider.URL + "/v1",
		APIKey:  "test-key",
		Model:   "test-vision",
	})
	if err != nil {
		t.Fatal(err)
	}
	adapter := &server{token: "internal-key", slot: make(chan struct{}, 1)}
	upload := func(scanned bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/process", bytes.NewReader(samplePDF(scanned)))
		req.Header.Set("Authorization", "Bearer internal-key")
		response := httptest.NewRecorder()
		adapter.process(response, req)
		return response
	}

	if response := upload(false); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "native text layer") {
		t.Fatalf("text PDF without a configured model: %d %s", response.Code, response.Body.String())
	}
	if response := upload(true); response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), "PDF page 2") {
		t.Fatalf("scan before model configuration: %d %s", response.Code, response.Body.String())
	}
	adapter.vision = vision
	response := upload(true)
	var docs []document
	if err := json.Unmarshal(response.Body.Bytes(), &docs); response.Code != http.StatusOK || err != nil || len(docs) != 2 {
		t.Fatalf("mixed PDF: %d %s", response.Code, response.Body.String())
	}
	if docs[0].Content != "native text layer" || docs[0].Metadata.Page != 0 ||
		docs[1].Content != "recognized scan" || docs[1].Metadata.PageLabel != "2" || docs[1].Metadata.TotalPages != 3 || calls.Load() != 1 {
		t.Fatalf("unexpected documents or vision call count (%d): %+v", calls.Load(), docs)
	}
}

func samplePDF(scanned bool) []byte {
	kids, count := "4 0 R 9 0 R", 2
	if scanned {
		kids, count = "4 0 R 6 0 R 9 0 R", 3
	}
	stream := func(options, body string) string {
		return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", options, len(body), body)
	}
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Count %d /Kids [%s] /MediaBox [0 0 150 150] >>", count, kids),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		"<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 3 0 R >> >> /Contents 5 0 R >>",
		stream("", "BT /F1 12 Tf 10 90 Td (native text layer) Tj ET"),
		"<< /Type /Page /Parent 2 0 R /Resources << /XObject << /Scan 8 0 R >> >> /Contents 7 0 R >>",
		stream("", "q 90 0 0 90 25 25 cm /Scan Do Q"),
		stream("/Type /XObject /Subtype /Image /Width 2 /Height 2 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x00\xff\xff\x00"),
		"<< /Type /Page /Parent 2 0 R >>",
	}
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	var offsets []int
	for i, object := range objects {
		offsets = append(offsets, pdf.Len())
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%EOF\n", len(objects)+1, xref)
	return pdf.Bytes()
}
