package commands

import (
	"strings"
	"testing"
)

func TestConfirmExecutionDelete(t *testing.T) {
	ok, err := confirmExecutionDelete(strings.NewReader("y\n"), true, []string{"exec-1"})
	if err != nil || !ok {
		t.Fatalf("expected confirmation, got ok=%v err=%v", ok, err)
	}
	ok, err = confirmExecutionDelete(strings.NewReader("n\n"), true, []string{"exec-1"})
	if err != nil || ok {
		t.Fatalf("expected refusal, got ok=%v err=%v", ok, err)
	}
	if _, err = confirmExecutionDelete(strings.NewReader("y\n"), false, []string{"exec-1"}); err == nil {
		t.Fatal("expected error for non-terminal stdin")
	}
}
