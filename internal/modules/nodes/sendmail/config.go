package sendmail

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"strings"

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
	ConfigReasonLineBreak   ConfigReason = "has a line break or a NUL character"
	ConfigReasonNUL         ConfigReason = "has a NUL character"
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
	switch {
	case breaksTheHeader(r.Subject):
		return Config{}, &ConfigError{Field: "subject", Reason: ConfigReasonLineBreak}
	case strings.TrimSpace(r.Subject) == "":
		return Config{}, &ConfigError{Field: "subject", Reason: ConfigReasonRequired}
	case strings.ContainsRune(r.Text, 0):
		return Config{}, &ConfigError{Field: "text", Reason: ConfigReasonNUL}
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
	if breaksTheHeader(s) {
		return nil, &ConfigError{Field: field, Reason: ConfigReasonLineBreak}
	}
	if strings.TrimSpace(s) == "" {
		return nil, &ConfigError{Field: field, Reason: ConfigReasonRequired}
	}
	a, err := mail.ParseAddress(s)
	if err != nil {
		return nil, &ConfigError{Field: field, Reason: ConfigReasonNotAnEmail, Detail: fmt.Sprintf("%q: %v", s, err)}
	}
	return a, nil
}

func breaksTheHeader(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}
