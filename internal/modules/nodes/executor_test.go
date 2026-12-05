package nodes_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/idpedro/gowtf/internal/modules/nodes"
)

func TestPermanentMarksAnErrorThatErrorsAsFindsThroughWrapping(t *testing.T) {
	cause := errors.New("invalid address")
	err := fmt.Errorf("send: %w", nodes.Permanent(cause))

	var perm *nodes.PermanentError
	if !errors.As(err, &perm) {
		t.Fatalf("errors.As did not find the permanent error in %v", err)
	}
	if !errors.Is(err, cause) {
		t.Errorf("the cause is lost: %v", err)
	}
	if err.Error() != "send: invalid address" {
		t.Errorf("message = %q, want the cause's message unchanged", err.Error())
	}
}

func TestPermanentOfNilIsNil(t *testing.T) {
	if err := nodes.Permanent(nil); err != nil {
		t.Errorf("Permanent(nil) = %v, want nil", err)
	}
}

func TestAPlainErrorIsNotPermanent(t *testing.T) {
	var perm *nodes.PermanentError
	if errors.As(errors.New("timeout"), &perm) {
		t.Error("a plain error was classified as permanent")
	}
}

func TestUncertainMarksAnErrorThatErrorsAsFindsThroughWrapping(t *testing.T) {
	cause := errors.New("connection reset after the message")
	err := fmt.Errorf("send: %w", nodes.Uncertain(cause))

	var uncertain *nodes.UncertainError
	if !errors.As(err, &uncertain) {
		t.Fatalf("errors.As did not find the uncertain error in %v", err)
	}
	if !errors.Is(err, cause) {
		t.Errorf("the cause is lost: %v", err)
	}
	if err.Error() != "send: connection reset after the message" {
		t.Errorf("message = %q, want the cause's message unchanged", err.Error())
	}
	var perm *nodes.PermanentError
	if errors.As(err, &perm) {
		t.Error("an uncertain error was classified as permanent")
	}
}

func TestUncertainOfNilIsNil(t *testing.T) {
	if err := nodes.Uncertain(nil); err != nil {
		t.Errorf("Uncertain(nil) = %v, want nil", err)
	}
}
