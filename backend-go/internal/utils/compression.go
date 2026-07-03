package utils

import (
	"bytes"
	"compress/gzip"
	"io"
	"log"
	"net/http"
)

func DecompressGzipIfNeeded(resp *http.Response, bodyBytes []byte) []byte {
	if resp.Header.Get("Content-Encoding") != "gzip" {
		return bodyBytes
	}

	reader, err := gzip.NewReader(bytes.NewReader(bodyBytes))
	if err != nil {
		log.Printf("⚠️ Failed to create gzip reader: %v", err)
		return bodyBytes
	}
	defer reader.Close()

	decompressed, err := io.ReadAll(reader)
	if err != nil {
		log.Printf("⚠️ Failed to read gzip response body: %v", err)
		return bodyBytes
	}

	return decompressed
}
