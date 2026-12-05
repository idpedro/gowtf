package sendmail

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"mime/quotedprintable"
	"strings"
	"time"
)

const foldAt = 78

func MessageID(idempotencyKey, from string) string {
	sum := sha256.Sum256([]byte(idempotencyKey))
	return hex.EncodeToString(sum[:16]) + "@" + from[strings.LastIndex(from, "@")+1:]
}

func message(c Config, messageID string, date time.Time) []byte {
	var b bytes.Buffer
	for _, h := range [][2]string{
		{"From", c.From.String()},
		{"To", c.To.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", c.Subject)},
		{"Message-ID", "<" + messageID + ">"},
		{"Date", date.Format(time.RFC1123Z)},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		b.WriteString(fold(h[0], h[1]))
	}
	b.WriteString("\r\n")
	body := quotedprintable.NewWriter(&b)
	_, _ = body.Write([]byte(c.Text))
	_ = body.Close()
	return b.Bytes()
}

func fold(name, value string) string {
	var b strings.Builder
	line := len(name) + 1
	b.WriteString(name + ":")
	for word := range strings.SplitSeq(value, " ") {
		if word != "" && line+1+len(word) > foldAt {
			b.WriteString("\r\n")
			line = 0
		}
		b.WriteString(" " + word)
		line += 1 + len(word)
	}
	b.WriteString("\r\n")
	return b.String()
}
