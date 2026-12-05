package sendmail

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"unicode/utf8"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

const Type = "send_mail"

var Spec = nodes.Spec{
	Type:        Type,
	Kind:        nodes.KindEffect,
	OnUncertain: nodes.Fail,
	ParseConfig: func(raw json.RawMessage) (any, error) { return Parse(raw) },
}

type Config struct {
	From    *mail.Address
	To      *mail.Address
	Subject string
	Text    string
}

type ConfigReason string

const (
	ConfigReasonNotAnObject ConfigReason = "want an object with from, to, subject and text"
	ConfigReasonWrongType   ConfigReason = "has the wrong JSON type"
	ConfigReasonRequired    ConfigReason = "is required"
	ConfigReasonNotAnEmail  ConfigReason = "is not an e-mail address"
	ConfigReasonLineBreak   ConfigReason = "has a line break"
	ConfigReasonNUL         ConfigReason = "has a NUL character"
	ConfigReasonTooLong     ConfigReason = "is too long"
)

const (
	MaxAddressBytes = 254
	MaxSubjectRunes = 200
	MaxTextBytes    = 64 << 10
)

type ConfigError struct {
	Field  string
	Reason ConfigReason
	Detail string
}

func (e *ConfigError) Error() string {
	msg := "sendmail: "
	if e.Field != "" {
		msg += e.Field + ": "
	}
	msg += string(e.Reason)
	if e.Detail != "" {
		msg += ": " + e.Detail
	}
	return msg
}

type rawConfig struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Text    string `json:"text"`
}

func Parse(raw json.RawMessage) (Config, error) {
	r, err := decode(raw)
	if err != nil {
		return Config{}, err
	}
	var c Config
	if c.From, err = parseAddress("from", r.From); err != nil {
		return Config{}, err
	}
	if c.To, err = parseAddress("to", r.To); err != nil {
		return Config{}, err
	}
	if err := checkHeader("subject", r.Subject); err != nil {
		return Config{}, err
	}
	switch n := utf8.RuneCountInString(r.Subject); {
	case strings.TrimSpace(r.Subject) == "":
		return Config{}, &ConfigError{Field: "subject", Reason: ConfigReasonRequired}
	case n > MaxSubjectRunes:
		return Config{}, &ConfigError{Field: "subject", Reason: ConfigReasonTooLong, Detail: fmt.Sprintf("%d characters, want at most %d", n, MaxSubjectRunes)}
	}
	switch {
	case strings.ContainsRune(r.Text, 0):
		return Config{}, &ConfigError{Field: "text", Reason: ConfigReasonNUL}
	case len(r.Text) > MaxTextBytes:
		return Config{}, &ConfigError{Field: "text", Reason: ConfigReasonTooLong, Detail: fmt.Sprintf("%d bytes, want at most %d", len(r.Text), MaxTextBytes)}
	}
	c.Subject, c.Text = r.Subject, r.Text
	return c, nil
}

func decode(raw json.RawMessage) (rawConfig, error) {
	var r rawConfig
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	err := dec.Decode(&r)
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &typeErr) && typeErr.Field != "":
		return rawConfig{}, &ConfigError{Field: typeErr.Field, Reason: ConfigReasonWrongType, Detail: fmt.Sprintf("want a %s, got a JSON %s", typeErr.Type, typeErr.Value)}
	case err != nil:
		return rawConfig{}, &ConfigError{Reason: ConfigReasonNotAnObject, Detail: err.Error()}
	}
	return r, nil
}

func parseAddress(field, s string) (*mail.Address, error) {
	if err := checkHeader(field, s); err != nil {
		return nil, err
	}
	switch {
	case strings.TrimSpace(s) == "":
		return nil, &ConfigError{Field: field, Reason: ConfigReasonRequired}
	case len(s) > MaxAddressBytes:
		return nil, &ConfigError{Field: field, Reason: ConfigReasonTooLong, Detail: fmt.Sprintf("%d bytes, want at most %d", len(s), MaxAddressBytes)}
	}
	a, err := mail.ParseAddress(s)
	if err != nil {
		return nil, &ConfigError{Field: field, Reason: ConfigReasonNotAnEmail, Detail: fmt.Sprintf("%q: %v", s, err)}
	}
	return a, nil
}

func checkHeader(field, s string) error {
	switch {
	case strings.ContainsAny(s, "\r\n"):
		return &ConfigError{Field: field, Reason: ConfigReasonLineBreak}
	case strings.ContainsRune(s, 0):
		return &ConfigError{Field: field, Reason: ConfigReasonNUL}
	}
	return nil
}
