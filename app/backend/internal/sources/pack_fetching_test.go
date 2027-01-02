package sources

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
)

func TestPackFetchingItemsClosedFinishedDoesNotBlockEarlierEpisode(t *testing.T) {
	ctx := context.Background()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(tvRSS()))
	})
	f := seedShow(t, srv.URL+"/api", nil)
	ep1, ep2, ep3 := f.items["S01E01"], f.items["S01E02"], f.items["S01E03"]
	ep1Slot, ep2Slot, ep3Slot := f.slots["S01E01"], f.slots["S01E02"], f.slots["S01E03"]
	if ep1 == 0 || ep2 == 0 || ep3 == 0 || ep1Slot == 0 || ep2Slot == 0 || ep3Slot == 0 {
		t.Fatalf("missing seeded episodes: items=%v slots=%v", f.items, f.slots)
	}

	// Mark ep2 and ep3 in_library; ep1 is wanted (earlier episode).
	exec(t, f.fixture, "UPDATE slots SET state = 'in_library' WHERE id IN (?, ?)", ep2Slot, ep3Slot)
	exec(t, f.fixture, "UPDATE slots SET state = 'wanted' WHERE id = ?", ep1Slot)

	pack := []domain.PackFile{
		{I: 0, On: false, Items: []int64{ep1}, Slots: []int64{ep1Slot}, Eps: []int{1}},
		{I: 1, On: true, Items: []int64{ep2}, Slots: []int64{ep2Slot}, Eps: []int{2}},
		{I: 2, On: false, Items: []int64{ep3}, Slots: []int64{ep3Slot}, Eps: []int{3}},
	}
	rawPack, err := json.Marshal(pack)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, f.fixture, `INSERT INTO downloaders (id, created_at, created_by, updated_at, updated_by, name, adapter, protocol, url)
		VALUES (1, '2026-01-01T00:00:00Z', '{}', '2026-01-01T00:00:00Z', '{}', 'qBittorrent', 'qbittorrent', 'torrent', 'http://127.0.0.1:1')`)
	exec(t, f.fixture, `INSERT INTO downloads (created_at, created_by, updated_at, updated_by, downloader_id, slot_ids, external_id, progress, state, started_by, pack_files)
		VALUES ('2026-01-01T00:00:00Z', '{}', '2026-01-01T00:00:00Z', '{}', 1, json_array(?), 'packhash1', 1, 'finished', '{}', ?)`, ep2Slot, string(rawPack))

	got, err := packFetchingItems(ctx, f.s.Read(), f.titleID)
	if err != nil {
		t.Fatal(err)
	}
	if got[ep1] {
		t.Fatalf("closed finished pack blocked earlier episode ep1: %v", got)
	}

	// If a post-cursor episode (ep3) is still wanted and kept up to date, the finished pack stays blocking.
	exec(t, f.fixture, "UPDATE slots SET state = 'wanted' WHERE id = ?", ep3Slot)
	got, err = packFetchingItems(ctx, f.s.Read(), f.titleID)
	if err != nil {
		t.Fatal(err)
	}
	if got[ep1] || !got[ep3] {
		t.Fatalf("finished pack holds the episode still to come and not the one behind: %v", got)
	}

	// Verify EXPLAIN QUERY PLAN runs cleanly on the shared production constant.
	rows, err := f.s.Read().QueryContext(ctx, "EXPLAIN QUERY PLAN "+packFetchingItemsSQL, f.titleID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	planText := strings.Join(plan, "\n")
	if !strings.Contains(planText, "items_title") || !strings.Contains(planText, "SCAN d") {
		t.Fatalf("unexpected query plan: %v", plan)
	}
}
