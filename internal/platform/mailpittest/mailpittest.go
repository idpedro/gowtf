package mailpittest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

const notConfigured = "MAILPIT_URL or NODES_SMTP_ADDR not set"

const (
	arrival = 5 * time.Second
	quiet   = time.Second
	poll    = 20 * time.Millisecond
)

var client = &http.Client{Timeout: 5 * time.Second}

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

func New(t testing.TB) Mailpit {
	t.Helper()
	return newFromEnv(t, os.LookupEnv)
}

func newFromEnv(t testing.TB, lookup func(string) (string, bool)) Mailpit {
	t.Helper()
	webURL, _ := lookup("MAILPIT_URL")
	smtpAddr, _ := lookup("NODES_SMTP_ADDR")
	if webURL != "" && smtpAddr != "" {
		return Mailpit{URL: webURL, SMTPAddr: smtpAddr}
	}
	if _, ci := lookup("CI"); ci {
		t.Fatal(notConfigured + " in CI, where the Mailpit tests must run")
		return Mailpit{}
	}
	t.Skip(notConfigured)
	return Mailpit{}
}

func (m Mailpit) Messages(t testing.TB, messageID string) []Message {
	t.Helper()
	q := url.Values{"query": {"message-id:" + messageID}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, m.URL+"/api/v1/search?"+q.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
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

func (m Mailpit) Arrived(t testing.TB, messageID string, n int) []Message {
	t.Helper()
	deadline := time.Now().Add(arrival)
	for {
		got := m.Messages(t, messageID)
		if len(got) >= n || time.Now().After(deadline) {
			return got
		}
		time.Sleep(poll)
	}
}

// Exactly waits for n messages and then watches the count for a quiet period, so a late duplicate shows up.
func (m Mailpit) Exactly(t testing.TB, messageID string, n int) []Message {
	t.Helper()
	got := m.Arrived(t, messageID, n)
	for until := time.Now().Add(quiet); len(got) == n && time.Now().Before(until); {
		time.Sleep(poll)
		got = m.Messages(t, messageID)
	}
	return got
}
