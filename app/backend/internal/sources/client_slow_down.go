package sources

import (
	"encoding/xml"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/outbound"
)

// maxRetryAfter caps a Source's Retry-After, in seconds (one day).
const maxRetryAfter = 86400

// Backoff is how long a Source stays paused after n failures in a row: one
// minute, doubling, at most six hours.
func Backoff(n int) time.Duration {
	d := time.Minute
	for i := 1; i < n && d < 6*time.Hour; i++ {
		d *= 2
	}
	return min(d, 6*time.Hour)
}

// unreachedMost is the failure count at which the wait stops growing for a
// Source no connection could be made to: 8 minutes.
const unreachedMost = 4

// errUnreached marks a call that never got a connection: no network, a name
// that could not be looked up, a refused or unanswered connection, also one
// cut off by the time limit. That is as often this side (a network or VPN that
// is down, Prowlarr restarting) as the site. A Source that answered, was too
// slow to, or broke off a connection is not marked, nor is one behind a proxy
// that answered.
var errUnreached = errors.New("no connection was made")

func unreached(err error) bool { return errors.Is(err, errUnreached) }

// retryAfter reads a Retry-After header, in seconds or as a date, capped at a
// day; 0 when it is missing, odd or already past.
func retryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if s, err := strconv.ParseInt(v, 10, 64); err == nil {
		if s <= 0 {
			return 0
		}
		return time.Duration(min(s, maxRetryAfter)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return min(t.Sub(now).Round(time.Second), maxRetryAfter*time.Second)
	}
	return 0
}

// slowReason is the description of a Newznab or Torznab error answer
// (<error code="429" description="..."/>), kept short and on one line; ""
// when the body is not one.
func slowReason(body []byte) string {
	var x struct {
		XMLName     xml.Name
		Description string `xml:"description,attr"`
	}
	if outbound.UnmarshalNamesXML(body, &x) != nil || !strings.EqualFold(x.XMLName.Local, "error") {
		return ""
	}
	d := strings.Join(strings.FieldsFunc(x.Description, func(r rune) bool { return r < ' ' || r == ' ' || r == 0x7f }), " ")
	d = strings.TrimRight(d, ". ")
	if r := []rune(d); len(r) > 160 {
		d = strings.TrimSpace(string(r[:160])) + "…"
	}
	return d
}
