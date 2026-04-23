package downloader

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"fb-scrape/internal/output"
)

var invalidFileRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func DownloadMedia(ctx context.Context, client *http.Client, jobDir string, media []output.Media) ([]output.DownloadedFile, []output.JobError) {
	mediaDir := filepath.Join(jobDir, "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		return nil, []output.JobError{{Stage: "download", Message: fmt.Sprintf("create media dir: %v", err)}}
	}

	var files []output.DownloadedFile
	var errs []output.JobError

	for i, item := range media {
		if strings.TrimSpace(item.URL) == "" {
			continue
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, item.URL, nil)
		if err != nil {
			errs = append(errs, output.JobError{Stage: "download", Message: fmt.Sprintf("build request for media %d: %v", i, err)})
			continue
		}

		resp, err := client.Do(req)
		if err != nil {
			errs = append(errs, output.JobError{Stage: "download", Message: fmt.Sprintf("download media %d: %v", i, err)})
			continue
		}

		func() {
			defer resp.Body.Close()

			if resp.StatusCode >= 400 {
				errs = append(errs, output.JobError{Stage: "download", Message: fmt.Sprintf("download media %d: unexpected status %s", i, resp.Status)})
				return
			}

			filename := buildFilename(i, item, resp.Header.Get("Content-Type"))
			targetPath := filepath.Join(mediaDir, filename)
			file, err := os.Create(targetPath)
			if err != nil {
				errs = append(errs, output.JobError{Stage: "download", Message: fmt.Sprintf("create file for media %d: %v", i, err)})
				return
			}

			size, copyErr := io.Copy(file, resp.Body)
			closeErr := file.Close()
			if copyErr != nil {
				_ = os.Remove(targetPath)
				errs = append(errs, output.JobError{Stage: "download", Message: fmt.Sprintf("save media %d: %v", i, copyErr)})
				return
			}
			if closeErr != nil {
				_ = os.Remove(targetPath)
				errs = append(errs, output.JobError{Stage: "download", Message: fmt.Sprintf("close media %d: %v", i, closeErr)})
				return
			}

			files = append(files, output.DownloadedFile{
				Path:      filepath.ToSlash(filepath.Join("media", filename)),
				URL:       item.URL,
				MediaType: item.Type,
				SizeBytes: size,
			})
		}()
	}

	return files, errs
}

func buildFilename(index int, item output.Media, contentType string) string {
	ext := extensionFromMedia(item.URL, contentType)
	base := sanitizeFilename(item.Type)
	if base == "" {
		base = "media"
	}
	return fmt.Sprintf("%02d-%s%s", index+1, base, ext)
}

func extensionFromMedia(rawURL, contentType string) string {
	if contentType != "" {
		if exts, _ := mime.ExtensionsByType(strings.Split(contentType, ";")[0]); len(exts) > 0 {
			return exts[0]
		}
	}

	if parsed, err := url.Parse(rawURL); err == nil {
		if ext := path.Ext(parsed.Path); ext != "" && len(ext) <= 6 {
			return ext
		}
	}

	return ".bin"
}

func sanitizeFilename(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" {
		return ""
	}
	return strings.Trim(invalidFileRe.ReplaceAllString(value, "-"), "-")
}
