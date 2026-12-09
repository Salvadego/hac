package hac

import (
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"sync"
)

// resettableJar is a cookie jar that can be emptied while other goroutines use
// it. http.Client reads its Jar field without locking, so the field itself must
// never be reassigned after the client is built; this jar swaps its inner jar
// under a lock instead.
type resettableJar struct {
	mutex sync.RWMutex
	inner *cookiejar.Jar
}

func newResettableJar() *resettableJar {
	return &resettableJar{inner: newCookieJar()}
}

func newCookieJar() *cookiejar.Jar {
	jar, err := cookiejar.New(nil)
	if err != nil {
		// cookiejar.New only fails for a broken PublicSuffixList, and nil has none.
		panic("hac: cookiejar.New(nil) failed: " + err.Error())
	}
	return jar
}

func (j *resettableJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mutex.RLock()
	defer j.mutex.RUnlock()
	j.inner.SetCookies(u, cookies)
}

func (j *resettableJar) Cookies(u *url.URL) []*http.Cookie {
	j.mutex.RLock()
	defer j.mutex.RUnlock()
	return j.inner.Cookies(u)
}

func (j *resettableJar) reset() {
	j.mutex.Lock()
	defer j.mutex.Unlock()
	j.inner = newCookieJar()
}
