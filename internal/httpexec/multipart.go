package httpexec

import (
	"strconv"
	"strings"

	"github.com/restcli/restcli/v3/internal/env"
)

// EncodeMultipart encodes a resolved multipart body the way ijhttp does, but with
// the boundary from the request's Content-Type (ijhttp generates its own and
// rewrites the header; keeping the user's boundary leaves the header valid).
// Per part, ijhttp writes header names lower-case, then adds `content-length`,
// a default `content-type` (`*/*; charset=UTF-8` for text, `*/*` for file
// parts) and `content-transfer-encoding: binary` for file parts.
func EncodeMultipart(m *env.Multipart) []byte {
	var b strings.Builder
	for _, p := range m.Parts {
		isFile := p.FileName != ""
		b.WriteString("--" + m.Boundary + "\r\n")
		var contentType string
		hasCTE := false
		for _, h := range p.Headers {
			name := strings.ToLower(h.Name)
			switch name {
			case "content-type":
				contentType = h.Value
				continue
			case "content-length":
				continue
			case "content-transfer-encoding":
				hasCTE = true
			}
			b.WriteString(name + ": " + h.Value + "\r\n")
		}
		b.WriteString("content-length: " + strconv.Itoa(len(p.Content)) + "\r\n")
		if contentType == "" {
			contentType = "*/*; charset=UTF-8"
			if isFile {
				contentType = "*/*"
			}
		}
		b.WriteString("content-type: " + contentType + "\r\n")
		if isFile && !hasCTE {
			b.WriteString("content-transfer-encoding: binary\r\n")
		}
		b.WriteString("\r\n")
		b.Write(p.Content)
		b.WriteString("\r\n")
	}
	b.WriteString("--" + m.Boundary + "--\r\n")
	return []byte(b.String())
}
