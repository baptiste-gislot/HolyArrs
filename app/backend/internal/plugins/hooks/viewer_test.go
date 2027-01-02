package hooks

import (
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
)

func TestPageFileSaysWhoIsLooking(t *testing.T) {
	// The owner on the requests-only address counts as a member there.
	here := &webserver.Caller{Via: "session", UserID: owner.UserID, Role: webserver.RoleMember, OwnerHere: true}
	member := &webserver.Caller{Via: "session", UserID: owner.UserID + 1, Role: webserver.RoleMember}
	admin := &webserver.Caller{Via: "session", UserID: owner.UserID + 2, Role: webserver.RoleAdmin}
	// A key with no person behind it: nobody is looking.
	nobody := &webserver.Caller{Via: "api_key", Role: webserver.RoleOwner}
	people, pages := []string{"pages.add", "requests.users.read"}, []string{"pages.add"}
	id := func(who *webserver.Caller) string { return `{"id":` + strconv.FormatInt(who.UserID, 10) + `,` }
	for _, c := range []struct {
		name   string
		who    *webserver.Caller
		scopes []string
		want   string
	}{
		{"owner", owner, people, id(owner) + `"owner":true}`},
		{"owner, requests address", here, people, id(here) + `"owner":true}`},
		{"admin", admin, people, id(admin) + `"owner":false}`},
		{"member", member, people, id(member) + `"owner":false}`},
		{"nobody", nobody, people, ""},
		{"owner, no permission", owner, pages, `{"owner":true}`},
		{"owner, requests address, no permission", here, pages, `{"owner":true}`},
		{"admin, no permission", admin, pages, `{"owner":false}`},
		{"member, no permission", member, pages, `{"owner":false}`},
		{"nobody, no permission", nobody, pages, ""},
	} {
		g := newRig(t, map[string][]string{"player": c.scopes})
		g.h.Access = func(string, string) (string, bool) { return "everyone", false }
		got := ""
		stub(t, g.h.Reg.Broker, "player", Pages, func(j Job) Answer {
			got = string(j.Payload)
			raw, _ := json.Marshal(FeedAnswer{Status: 200, Body: []byte("x")})
			return Answer{Data: raw}
		})
		g.do(plug("player"), "PUT", "/api/v1/plugin-hooks/pages", `[{"id":"p","title":"P","file":"index.html"}]`)
		var out struct{ URL string }
		_ = json.Unmarshal(g.do(c.who, "POST", "/api/v1/plugin-pages/player/p/open", "").Body.Bytes(), &out)
		g.mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", strings.TrimSuffix(out.URL, "index.html")+"a.js?viewer=99", nil))
		var sent struct{ Viewer json.RawMessage }
		_ = json.Unmarshal([]byte(got), &sent)
		if !strings.Contains(got, `"path":"a.js"`) || string(sent.Viewer) != c.want {
			t.Errorf("%s: %s, want viewer %q", c.name, got, c.want)
		}
	}
}
