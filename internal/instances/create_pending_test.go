package instances

import (
	"errors"
	"testing"
)

func TestCreatePendingErrorWrapsCauseAndCarriesInstance(t *testing.T) {
	cause := errors.New("hook clone-repo: pod Pending")
	instance := &Instance{}
	err := &CreatePendingError{Instance: instance, Cause: cause, Timeout: true}
	var got *CreatePendingError
	if !errors.As(err, &got) || got.Instance != instance || !got.Timeout {
		t.Fatalf("errors.As did not preserve pending create details: %#v", got)
	}
	if !errors.Is(err, cause) || err.Error() != cause.Error() {
		t.Fatalf("error does not preserve cause: %v", err)
	}
}
