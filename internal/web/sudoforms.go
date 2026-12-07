package web

import (
	"net/url"
	"sync"
	"time"
)

const keptPerUser = 4

type keptForm struct {
	user int64
	form url.Values
	at   time.Time
}

type keptForms struct {
	now   func() time.Time
	mu    sync.Mutex
	forms map[string]keptForm
}

func newKeptForms(now func() time.Time) *keptForms {
	return &keptForms{now: now, forms: map[string]keptForm{}}
}

func (k *keptForms) put(state string, user int64, form url.Values) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dropExpired()
	oldest, held := "", 0
	for s, f := range k.forms {
		if f.user != user {
			continue
		}
		held++
		if oldest == "" || f.at.Before(k.forms[oldest].at) {
			oldest = s
		}
	}
	if held >= keptPerUser {
		delete(k.forms, oldest)
	}
	k.forms[state] = keptForm{user: user, form: form, at: k.now()}
}

func (k *keptForms) take(state string, user int64) (url.Values, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dropExpired()
	f, ok := k.forms[state]
	if !ok || f.user != user {
		return nil, false
	}
	delete(k.forms, state)
	return f.form, true
}

func (k *keptForms) dropExpired() {
	for s, f := range k.forms {
		if k.now().Sub(f.at) > signInFor {
			delete(k.forms, s)
		}
	}
}
