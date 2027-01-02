package importer

import (
	"path/filepath"
	"strings"
)

// CleanByHandPath validates a by-hand path against the allowed places.
func CleanByHandPath(p string, places ByHandPlaces) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" || strings.ContainsRune(p, 0) || !filepath.IsAbs(p) {
		return "", ErrByHandPath
	}
	if strings.HasPrefix(filepath.VolumeName(p), `\\`) {
		return "", ErrByHandPath
	}
	for _, part := range strings.Split(filepath.ToSlash(p), "/") {
		if part == ".." {
			return "", ErrByHandPath
		}
	}
	p = filepath.Clean(p)
	root := places.within(p)
	if root == "" {
		return "", places.Refusal()
	}
	// Rebuilt from the allowed place and a local remainder, so every later
	// stat, link check or copy works on a path that cannot leave it.
	rel, err := filepath.Rel(root, p)
	if err != nil || !filepath.IsLocal(rel) {
		return "", places.Refusal()
	}
	p = filepath.Join(root, rel)
	if _, err := byHandStat(p); err != nil {
		return "", ErrByHandPath
	}
	if !places.Holds(p) {
		return "", places.Refusal()
	}
	return p, nil
}
