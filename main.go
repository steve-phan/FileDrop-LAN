package main

import (
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

// Embedded web UI.
//
// web/index.html and web/app.js are served by the Go server.
// Keeping them embedded makes the binary easy to distribute.
//
// Note: web/* is intentionally narrow to keep the embed surface small.
//
//go:embed web/*
var webAssets embed.FS

type uploadResponse struct {
	Saved []string `json:"saved"`
	Count int      `json:"count"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type savedFile struct {
	name string
}

func main() {
	var (
		port        = flag.Int("port", 8080, "listen port")
		dir         = flag.String("dir", "uploads", "uploads directory")
		maxUploadMB = flag.Int64("maxUploadMB", 1024, "max upload size (MB)")
		host        = flag.String("host", "0.0.0.0", "listen host")
	)
	flag.Parse()

	uploadDir := *dir
	if err := os.MkdirAll(uploadDir, 0o755); err != nil {
		fatalf("create uploads dir: %v", err)
	}

	token, err := newToken(32)
	if err != nil {
		fatalf("generate token: %v", err)
	}

	lanIP := getLANIP()
	if lanIP == "" {
		fmt.Println("Warning: could not auto-detect LAN IP; open with http://localhost:" + fmt.Sprint(*port) + "/?token=" + token)
		lanIP = "127.0.0.1"
	}

	url := fmt.Sprintf("http://%s:%d/?token=%s", lanIP, *port, token)
	fmt.Println(url)
	printQR(url)

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		// Serve HTML UI.
		if err := writeEmbedded(w, r, webAssets, "web/index.html", "text/html; charset=utf-8"); err != nil {
			httpErrorJSON(w, http.StatusInternalServerError, err)
			return
		}
	})
	mux.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) {
		if err := writeEmbedded(w, r, webAssets, "web/app.js", "application/javascript"); err != nil {
			httpErrorJSON(w, http.StatusInternalServerError, err)
			return
		}
	})
	mux.HandleFunc("/upload", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			httpErrorJSON(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
			return
		}
		handleUpload(w, r, token, uploadDir, *maxUploadMB)
	})
	mux.HandleFunc("/files", func(w http.ResponseWriter, r *http.Request) {
		// Optional helper endpoint: list files present in the uploads directory.
		if r.Method != http.MethodGet {
			httpErrorJSON(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
			return
		}
		handleListFiles(w, r, uploadDir, 50)
	})

	addr := fmt.Sprintf("%s:%d", *host, *port)
	fmt.Println("Listening on http://" + addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		fatalf("server error: %v", err)
	}
}

func handleUpload(w http.ResponseWriter, r *http.Request, uploadToken string, uploadDir string, maxUploadMB int64) {
	// Token check.
	got := r.URL.Query().Get("token")
	if got == "" || got != uploadToken {
		httpErrorJSON(w, http.StatusUnauthorized, errors.New("invalid or missing token"))
		return
	}

	maxUploadBytes := maxUploadMB * 1024 * 1024
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)

	// Parse multipart form.
	// ParseMultipartForm may buffer small parts in memory; large files are streamed when iterating multipart.File.
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			httpErrorJSON(w, http.StatusRequestEntityTooLarge, fmt.Errorf("upload too large: max %d MB", maxUploadMB))
			return
		}
		httpErrorJSON(w, http.StatusBadRequest, fmt.Errorf("invalid multipart form: %w", err))
		return
	}
	if r.MultipartForm == nil || r.MultipartForm.File == nil {
		httpErrorJSON(w, http.StatusBadRequest, errors.New("missing multipart form"))
		return
	}

	files := r.MultipartForm.File["file"]
	if len(files) == 0 {
		httpErrorJSON(w, http.StatusBadRequest, errors.New("no files received (field name must be `file`)"))
		return
	}

	var saved []savedFile

	for _, fh := range files {
		if fh == nil {
			continue
		}

		src, err := fh.Open()
		if err != nil {
			httpErrorJSON(w, http.StatusBadRequest, fmt.Errorf("open upload: %w", err))
			return
		}

		finalName, err := safeFinalFilename(fh.Filename)
		if err != nil {
			_ = src.Close()
			httpErrorJSON(w, http.StatusBadRequest, err)
			return
		}

		tmpFile, err := os.CreateTemp(uploadDir, "upload-*.tmp")
		if err != nil {
			_ = src.Close()
			httpErrorJSON(w, http.StatusInternalServerError, fmt.Errorf("create temp file: %w", err))
			return
		}

		tmpPath := tmpFile.Name()
		copyErr := copyMultipartFileToTempAndClose(tmpFile, src)
		// Ensure we don't leak open handles if copy fails.
		_ = src.Close()

		if copyErr != nil {
			_ = os.Remove(tmpPath)
			httpErrorJSON(w, http.StatusBadRequest, fmt.Errorf("save upload: %w", copyErr))
			return
		}

		finalPath := filepath.Join(uploadDir, finalName)
		if err := os.Rename(tmpPath, finalPath); err != nil {
			_ = os.Remove(tmpPath)
			httpErrorJSON(w, http.StatusInternalServerError, fmt.Errorf("finalize upload: %w", err))
			return
		}

		saved = append(saved, savedFile{name: finalName})
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(uploadResponse{
		Saved: namesFromSaved(saved),
		Count: len(saved),
	})
}

func handleListFiles(w http.ResponseWriter, r *http.Request, uploadDir string, limit int) {
	entries, err := os.ReadDir(uploadDir)
	if err != nil {
		httpErrorJSON(w, http.StatusInternalServerError, fmt.Errorf("read dir: %w", err))
		return
	}

	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		files = append(files, e.Name())
		if len(files) >= limit {
			break
		}
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"files": files,
	})
}

func copyMultipartFileToTempAndClose(tmp *os.File, src multipart.File) error {
	if tmp == nil || src == nil {
		return errors.New("invalid file handles")
	}
	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	return tmp.Close()
}

func safeFinalFilename(original string) (string, error) {
	base := filepath.Base(original)
	base = filepath.Clean(base)
	base = strings.TrimLeft(base, string(filepath.Separator))
	if base == "." || base == string(filepath.Separator) || base == "" {
		return "", errors.New("invalid filename")
	}

	// Prefix prevents collisions and makes filenames sortable.
	// Keep it simple; server side is already LAN-only with a token.
	return fmt.Sprintf("%d_%s", time.Now().UnixNano(), base), nil
}

func newToken(n int) (string, error) {
	if n <= 0 {
		return "", errors.New("token length must be > 0")
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	// URL-safe base64 without padding.
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func getLANIP() string {
	// UDP dial trick: returns the preferred outbound local IP without sending data.
	if ip := outboundIP(); ip != "" {
		return ip
	}

	// Fallback: scan interface addresses.
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok || ipnet == nil || ipnet.IP == nil {
			continue
		}
		ip := ipnet.IP
		if ip.IsLoopback() {
			continue
		}
		if ip.To4() == nil {
			continue
		}
		return ip.String()
	}
	return ""
}

func outboundIP() string {
	// Destination IP doesn't have to exist; this just chooses the local interface.
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer conn.Close()

	udpAddr, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || udpAddr == nil || udpAddr.IP == nil {
		return ""
	}
	if udpAddr.IP.IsLoopback() {
		return ""
	}
	if udpAddr.IP.To4() == nil {
		return ""
	}
	return udpAddr.IP.String()
}

func printQR(content string) {
	qr, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		fmt.Println("QR generation failed:", err)
		return
	}
	// ASCII QR is the most portable for terminal output.
	// Make it a bit smaller to reduce terminal clutter.
	qr.DisableBorder = true
	fmt.Println(qr.ToSmallString(false))
}

func writeEmbedded(w http.ResponseWriter, r *http.Request, fs embed.FS, filename, contentType string) error {
	b, err := fs.ReadFile(filename)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", contentType)
	// Keep it simple; UI is tiny and token changes per startup.
	_, _ = w.Write(b)
	return nil
}

func httpErrorJSON(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(errorResponse{
		Error: err.Error(),
	})
}

func namesFromSaved(saved []savedFile) []string {
	out := make([]string, 0, len(saved))
	for _, s := range saved {
		out = append(out, s.name)
	}
	return out
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
