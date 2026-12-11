package agentsession

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hermes keeps one state.db per profile, so a session launched with
// --profile saves its conversation under profiles/<p>, not the default home.
func TestCaptureHermesReadsTheLaunchProfileStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	launch := time.Now()
	writeHermesStoreAt(t, filepath.Join(home, "state.db"),
		hermesRow{id: "default-conv", source: "cli", cwd: "/repo", started: launch.Add(time.Second)})
	writeHermesStoreAt(t, filepath.Join(home, "profiles", "work", "state.db"),
		hermesRow{id: "work-conv", source: "cli", cwd: "/repo", started: launch.Add(time.Second)})

	id, ok := Capture("hermes", "/repo", launch, map[string]bool{}, "", "work")
	if !ok || id != "work-conv" {
		t.Fatalf("profile work: got id=%q ok=%v, want work-conv true", id, ok)
	}
	id, ok = Capture("hermes", "/repo", launch, map[string]bool{}, "", "")
	if !ok || id != "default-conv" {
		t.Fatalf("no profile: got id=%q ok=%v, want default-conv true", id, ok)
	}
}

func TestRecaptureHermesReadsTheLaunchProfileStore(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	base := time.Now().Add(-time.Hour)
	defaultDB := writeHermesStoreAt(t, filepath.Join(home, "state.db"),
		hermesRow{id: "default-conv", source: "cli", cwd: "/repo", started: base})
	workDB := writeHermesStoreAt(t, filepath.Join(home, "profiles", "work", "state.db"),
		hermesRow{id: "work-conv", source: "cli", cwd: "/repo", started: base})

	snapshot, ok := Snapshot("hermes", "/repo", "work")
	if _, held := snapshot["work-conv"]; !ok || !held || len(snapshot) != 2 {
		t.Fatalf("snapshot under profile work = %v ok=%v, want only work-conv", snapshot, ok)
	}
	if id, ok := Recapture("hermes", "/repo", "work", snapshot, map[string]bool{}); ok {
		t.Fatalf("an untouched conversation must not bind, got %q", id)
	}
	setHermesActivity(t, workDB, "work-conv", base.Add(10*time.Second))
	id, ok := Recapture("hermes", "/repo", "work", snapshot, map[string]bool{})
	if !ok || id != "work-conv" {
		t.Fatalf("profile work: got id=%q ok=%v, want work-conv true", id, ok)
	}

	// The default profile keeps reading the default store.
	defaultSnapshot, ok := Snapshot("hermes", "/repo", "")
	if _, held := defaultSnapshot["default-conv"]; !ok || !held || len(defaultSnapshot) != 2 {
		t.Fatalf("default snapshot = %v ok=%v, want only default-conv", defaultSnapshot, ok)
	}
	setHermesActivity(t, defaultDB, "default-conv", base.Add(10*time.Second))
	id, ok = Recapture("hermes", "/repo", "", defaultSnapshot, map[string]bool{})
	if !ok || id != "default-conv" {
		t.Fatalf("no profile: got id=%q ok=%v, want default-conv true", id, ok)
	}
}

// A relaunch snapshot taken before snapshots named their store came from the
// store hermes resolves without a profile (HERMES_HOME or active_profile).
// Against the profile's own store every conversation looks new, so it must
// not bind an untouched one.
func TestRecaptureHermesRefusesALegacyDefaultStoreSnapshot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	base := time.Now().Add(-time.Hour)
	writeHermesStoreAt(t, filepath.Join(home, "state.db"),
		hermesRow{id: "default-conv", source: "cli", cwd: "/repo", started: base})
	workDB := writeHermesStoreAt(t, filepath.Join(home, "profiles", "work", "state.db"),
		hermesRow{id: "work-conv", source: "cli", cwd: "/repo", started: base})

	legacy, ok := Snapshot("hermes", "/repo", "")
	if !ok {
		t.Fatal("default snapshot unavailable")
	}
	for key := range legacy {
		if strings.HasPrefix(key, hermesStoreKey) {
			delete(legacy, key)
		}
	}
	if id, ok := Recapture("hermes", "/repo", "work", legacy, map[string]bool{}); ok {
		t.Fatalf("a legacy default-store snapshot bound an untouched conversation: %q", id)
	}
	setHermesActivity(t, workDB, "work-conv", base.Add(10*time.Second))
	if id, ok := Recapture("hermes", "/repo", "work", legacy, map[string]bool{}); ok {
		t.Fatalf("a legacy default-store snapshot bound %q", id)
	}
	// The same snapshot still serves a session without a profile.
	if id, ok := Recapture("hermes", "/repo", "", legacy, map[string]bool{}); ok {
		t.Fatalf("untouched default conversation bound: %q", id)
	}
	// A snapshot of the default store is not the profile's either.
	named, _ := Snapshot("hermes", "/repo", "")
	if id, ok := Recapture("hermes", "/repo", "work", named, map[string]bool{}); ok {
		t.Fatalf("another store's snapshot bound %q", id)
	}
}
