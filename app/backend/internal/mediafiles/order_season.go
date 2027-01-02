package mediafiles

// FollowsOrder reports whether a show follows a chosen TMDB episode order.
// The show page then numbers seasons by that order, not by TMDB's own.
func (t Title) FollowsOrder() bool { return t.EpisodeGroupID != nil && *t.EpisodeGroupID != "" }

// OrderSeason is the episode's season in the show's chosen episode order;
// specials are season 0. It is false for an episode the order leaves out.
func (it Item) OrderSeason() (int, bool) {
	n := it.Numbers
	if n.AltSeason != nil && *n.AltSeason > 0 {
		return *n.AltSeason, true
	}
	return 0, n.Season != nil && *n.Season == 0
}

// PageNumbers is the season and episode the show page shows for an episode:
// the chosen order's when byOrder is set and the order has it, else TMDB's.
func (it Item) PageNumbers(byOrder bool) (season, episode int) {
	n := it.Numbers
	if byOrder && n.AltSeason != nil && n.AltEpisode != nil {
		return *n.AltSeason, *n.AltEpisode
	}
	if n.Season != nil {
		season = *n.Season
	}
	if n.Episode != nil {
		episode = *n.Episode
	}
	return season, episode
}
