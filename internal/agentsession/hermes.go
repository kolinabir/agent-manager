package agentsession

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var hermesProfilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// hermesActivitySQL is the freshest activity hermes itself computes: the
// mid-turn heartbeat and the newest message timestamp, either lagging the
// other, floored by the session start. A resumed conversation's first turn
// pushes one of the first two.
const hermesActivitySQL = `MAX(
	COALESCE(s.last_activity_at, s.started_at),
	COALESCE((SELECT MAX(m.timestamp) FROM messages m WHERE m.session_id = s.id), s.started_at),
	s.started_at
)`

func queryHermesActivity(ctx context.Context, db *sql.DB, add func(id string, sessionCwd sql.NullString, activity float64)) error {
	rows, err := db.QueryContext(ctx, `
		SELECT s.id, s.cwd, `+hermesActivitySQL+`
		FROM sessions s
		WHERE s.source = 'cli'`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id string
		var sessionCwd sql.NullString
		var activity float64
		if err := rows.Scan(&id, &sessionCwd, &activity); err != nil {
			return err
		}
		add(id, sessionCwd, activity)
	}
	return rows.Err()
}

// hermesStoreKey prefixes the snapshot entry naming the state.db it was taken
// from. A conversation id never holds ":" or "/", so it cannot collide.
const hermesStoreKey = "store:"

// hermesSnapshotFits reports whether the snapshot was taken from path. One
// taken before snapshots named their store carries no such entry: an older
// release read the store hermes resolves without a profile (HERMES_HOME or
// active_profile), so a snapshot without the marker fits only a session
// without a profile.
func hermesSnapshotFits(snapshot map[string]int64, path, profile string) bool {
	named := false
	for key := range snapshot {
		if strings.HasPrefix(key, hermesStoreKey) {
			named = true
			break
		}
	}
	if !named {
		return profile == ""
	}
	_, ok := snapshot[hermesStoreKey+path]
	return ok
}

func snapshotHermes(path, cwd string) (map[string]int64, bool) {
	db, err := openReadOnly(path)
	if err != nil {
		return nil, false
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	wantCwd := resolvePath(cwd)
	snapshot := map[string]int64{hermesStoreKey + path: 0}
	err = queryHermesActivity(ctx, db, func(id string, sessionCwd sql.NullString, activity float64) {
		if !sessionIDPattern.MatchString(id) || !sessionCwd.Valid || resolvePath(sessionCwd.String) != wantCwd {
			return
		}
		snapshot[id] = int64(activity * float64(time.Second))
	})
	if err != nil {
		return nil, false
	}
	return snapshot, true
}

// recaptureHermes admits the cwd's conversations whose activity columns
// outran the snapshot: the resumed session is the one that turned again.
// A snapshot of another state.db says nothing about this one, so every
// conversation here would look new: refuse it like a missing snapshot.
func recaptureHermes(path, cwd, profile string, snapshot map[string]int64, claimed map[string]bool) (string, bool) {
	if !hermesSnapshotFits(snapshot, path, profile) {
		return "", false
	}
	db, err := openReadOnly(path)
	if err != nil {
		return "", false
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	wantCwd := resolvePath(cwd)
	var cands []candidate
	err = queryHermesActivity(ctx, db, func(id string, sessionCwd sql.NullString, activity float64) {
		if !sessionIDPattern.MatchString(id) || claimed[id] || !sessionCwd.Valid || resolvePath(sessionCwd.String) != wantCwd {
			return
		}
		activityNs := int64(activity * float64(time.Second))
		if !afterSnapshot(snapshot, id, activityNs) {
			return
		}
		cands = append(cands, candidate{id: id, modTime: time.Unix(0, activityNs)})
	})
	if err != nil || len(cands) != 1 {
		return "", false
	}
	return cands[0].id, true
}

func hermesStateDB(env Env, profile string) string {
	root := strings.TrimSpace(env.get("HERMES_HOME"))
	if root != "" && filepath.Base(filepath.Dir(root)) == "profiles" {
		if profile == "" {
			return filepath.Join(root, "state.db")
		}
		root = filepath.Dir(filepath.Dir(root))
	}
	if root == "" {
		home, err := hermesDefaultHome(env)
		if err != nil {
			return ""
		}
		root = home
	}
	if profile == "" {
		if data, err := os.ReadFile(filepath.Join(root, "active_profile")); err == nil {
			profile = strings.TrimSpace(string(data))
		}
	}
	if profile != "" && profile != "default" && hermesProfilePattern.MatchString(profile) {
		return filepath.Join(root, "profiles", profile, "state.db")
	}
	return filepath.Join(root, "state.db")
}

// captureHermes finds the CLI conversation Hermes created after first input.
// Hermes records exact cwd and Unix creation time in state.db, which
// distinguishes parallel sessions in the same project.
func captureHermes(path, cwd string, launchedAt time.Time, claimed map[string]bool) (string, bool) {
	db, err := openReadOnly(path)
	if err != nil {
		return "", false
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, `
		SELECT id, cwd, started_at
		FROM sessions
		WHERE source = 'cli' AND started_at >= ?
		ORDER BY started_at ASC
		LIMIT 200`, float64(launchedAt.UnixNano())/float64(time.Second))
	if err != nil {
		return "", false
	}
	defer rows.Close()
	wantCwd := resolvePath(cwd)
	var cands []candidate
	for rows.Next() {
		var id string
		var sessionCwd sql.NullString
		var started float64
		if rows.Scan(&id, &sessionCwd, &started) != nil {
			return "", false
		}
		if !sessionIDPattern.MatchString(id) || claimed[id] || !sessionCwd.Valid || resolvePath(sessionCwd.String) != wantCwd {
			continue
		}
		cands = append(cands, candidate{id: id, modTime: time.Unix(0, int64(started*float64(time.Second)))})
	}
	if rows.Err() != nil {
		return "", false
	}
	return pickEarliest(cands)
}
