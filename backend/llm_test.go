package backend

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLlmAsk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, `{"response":"happy birthday","done":true}`)
	}))
	c := LLMConfig{URL: srv.URL}
	answer, err := c.Ask(context.Background(), "what should I write in my mom's birthday card?")
	if err != nil || answer != "happy birthday" {
		t.Errorf("Ask = %q, %v", answer, err)
	}

	srv.Close() // unreachable: an error, not the end of the program
	if _, err := c.Ask(context.Background(), "hello?"); err == nil {
		t.Error("no error from an unreachable server")
	}
}
