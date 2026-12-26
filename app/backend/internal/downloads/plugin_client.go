package downloads

import (
	"regexp"
	"strings"
	"unicode"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

var pluginIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// PluginAdapter says whether adapter is a download client a plugin serves:
// plugin-torrent, plugin-usenet, or plugin for a download type the plugin
// brings itself.
func PluginAdapter(adapter string) bool {
	return adapter == "plugin-torrent" || adapter == "plugin-usenet" || adapter == "plugin"
}

// PluginID reads the plugin id from a plugin download client's address,
// plugin://<id>.
func PluginID(raw string) (string, bool) {
	id, ok := strings.CutPrefix(raw, "plugin://")
	return id, ok && pluginIDRe.MatchString(id)
}

// PluginConn is the Downloader a plugin serves in place of the built-in code:
// the outside app's address and sign-in as the owner saved them, so one
// plugin can serve several Downloaders of its kind.
type PluginConn struct {
	ID       int64  `json:"id"`
	URL      string `json:"url"`
	Username string `json:"username,omitempty"`
	Secret   string `json:"secret,omitempty"`
	Category string `json:"category,omitempty"`
	// Categories are every category HolyArrs follows on the Downloader, the
	// main one first, as the built-in code takes them.
	Categories []string `json:"categories,omitempty"`
}

// ErrOtherCategory is the answer for a download that now sits in a category
// HolyArrs does not follow: the owner moved it, so it is not gone.
var ErrOtherCategory = errTransmissionForeign

// pluginServable are the built-in kinds a plugin may serve. Each kind is
// added once its official plugin answers what HolyArrs asks of that kind;
// Transmission needs only the calls every plugin download client has.
var pluginServable = map[string]bool{"transmission": true}

// pluginServed says a plugin serves d in place of the built-in code.
func (m *Manager) pluginServed(d domain.Downloader) bool {
	return d.Plugin != "" && pluginServable[d.Adapter] && m.PluginServe != nil
}

// newPlugin says plugin would be handed a sign-in it does not have yet. Going
// back to the built-in code hands it to nobody new.
func newPlugin(plugin, saved string) bool { return plugin != "" && plugin != saved }

// pluginKey says s can be a plugin client's key for one item: any short text
// without control characters (slskd uses UUIDs).
func pluginKey(s string) bool {
	return s != "" && len(s) <= 500 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// clientItemKey checks a request's id for one item of dr, and gives it back the way
// the client takes it.
func clientItemKey(dr domain.Downloader, id string) (string, error) {
	switch {
	case PluginAdapter(dr.Adapter):
		// A plugin's key goes back to it exactly as it wrote it.
		if pluginKey(id) {
			return id, nil
		}
	case dr.Protocol == "torrent":
		if h, err := qbitHash(id); err == nil {
			return h, nil
		}
	case dr.Protocol == "usenet":
		// A Usenet job id goes out exactly as the client wrote it.
		if h, err := UsenetID(id); err == nil {
			return h, nil
		}
	default:
		return "", ErrNotSupported
	}
	return "", ErrNotFound
}
