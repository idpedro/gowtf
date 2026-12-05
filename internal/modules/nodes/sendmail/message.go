package sendmail

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"mime"
	"mime/quotedprintable"
	"time"
)

func MessageID(idempotencyKey string) string {
	sum := sha256.Sum256([]byte(idempotencyKey))
	return hex.EncodeToString(sum[:16]) + "@gowtf"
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
		b.WriteString(h[0] + ": " + h[1] + "\r\n")
	}
	b.WriteString("\r\n")
	body := quotedprintable.NewWriter(&b)
	_, _ = body.Write([]byte(c.Text))
	_ = body.Close()
	return b.Bytes()
}
