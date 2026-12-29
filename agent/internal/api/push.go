package api

import (
	"crypto/rand"
	"crypto/subtle"
	"net/http"
	"strings"
	"sync"
	"time"

	"agent/internal/images"
)

const (
	codeLife  = 15 * time.Minute
	codeTries = 5
)

// PushCode lets a PC send one image. The token of the app never leaves the phone.
type PushCode struct {
	Code    string    `json:"code"`
	Expires time.Time `json:"expires"`
}

type code struct {
	now   func() time.Time
	mu    sync.Mutex
	is    PushCode
	wrong int
	busy  bool
}

func (c *code) make() PushCode {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.is, c.wrong = PushCode{rand.Text()[:10], c.now().Add(codeLife).UTC()}, 0
	return c.is
}

func (c *code) end() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.is = PushCode{}
}

func (c *code) valid(text string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.is.Code == "" || c.busy || !c.now().Before(c.is.Expires) {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToUpper(text)), []byte(c.is.Code)) != 1 {
		if c.wrong++; c.wrong >= codeTries {
			c.is = PushCode{}
		}
		return false
	}
	c.busy = true
	return true
}

// serve accepts one upload of an image and nothing else. The user still confirms it on the phone.
func (c *code) serve(w http.ResponseWriter, r *http.Request, text string, m *images.Manager) {
	if r.Method != "POST" || r.URL.Path != "/v1/images/uploads" {
		reply(w, 403, problem{Error: "a code from the app can only send an image"})
		return
	}
	if !c.valid(text) {
		reply(w, 401, problem{Error: "the code is wrong or too old. Make a new one in the app"})
		return
	}
	u, err := m.Receive(long(w, r))
	c.mu.Lock()
	c.busy = false
	if err == nil {
		c.is = PushCode{}
	}
	c.mu.Unlock()
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, 200, u)
}
