package mailpittest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

type Mailpit struct {
	URL      string
	SMTPAddr string
}

type Address struct {
	Name    string
	Address string
}

type Message struct {
	ID        string
	MessageID string
	From      Address
	To        []Address
	Subject   string
}

// New skips the test unless MAILPIT_URL (the web API) and NODES_SMTP_ADDR (where the worker sends) are set.
func New(t testing.TB) Mailpit {
	t.Helper()
	m := Mailpit{URL: os.Getenv("MAILPIT_URL"), SMTPAddr: os.Getenv("NODES_SMTP_ADDR")}
	if m.URL == "" || m.SMTPAddr == "" {
		t.Skip("MAILPIT_URL or NODES_SMTP_ADDR not set")
	}
	return m
}

func (m Mailpit) Messages(t testing.TB, messageID string) []Message {
	t.Helper()
	q := url.Values{"query": {"message-id:" + messageID}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, m.URL+"/api/v1/search?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("mailpit: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mailpit: search answered %s", resp.Status)
	}
	var body struct{ Messages []Message }
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("mailpit: decode the search: %v", err)
	}
	var out []Message
	for _, msg := range body.Messages {
		if msg.MessageID == messageID {
			out = append(out, msg)
		}
	}
	return out
}

// Arrived waits until Mailpit holds at least n messages with the Message-ID, and returns all of them.
func (m Mailpit) Arrived(t testing.TB, messageID string, n int) []Message {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got := m.Messages(t, messageID)
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
}
