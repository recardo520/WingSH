package store

import (
	"context"
	"strings"

	"wingsh/internal/protocol"
)

// PendingJobsForHosts reads only identifiers and lifecycle state. The desktop's
// approval queue alone omits active jobs and unresolved outcomes after restart.
func (s *Store) PendingJobsForHosts(ctx context.Context, hosts []string, after string, limit int) ([]protocol.PendingItem, error) {
	if len(hosts) == 0 {
		return nil, nil
	}
	args := make([]any, 0, len(hosts)+2)
	for _, id := range hosts {
		args = append(args, id)
	}
	args = append(args, after, limit)
	rows, err := s.read.QueryContext(ctx, `SELECT id,host_id,state FROM jobs WHERE host_id IN (`+strings.Repeat("?,", len(hosts)-1)+`?)
	 AND id>? AND (state IN ('pending_approval','queued','preparing','running','cancelling')
	 OR (state='unknown' AND NOT coalesce(json_extract(CAST(body AS TEXT),'$.resolved_manually'),0)))
	 ORDER BY id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []protocol.PendingItem
	for rows.Next() {
		v := protocol.PendingItem{Kind: "job"}
		if err := rows.Scan(&v.ID, &v.HostID, &v.State); err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return items, rows.Err()
}
