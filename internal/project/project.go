// Package project manages the registry of onboarded repositories and
// derives git facts (SHAs, churn, authorship, diffs). The engine
// injects those facts into prompts because agents run with read-only
// tools and cannot execute git themselves.
package project

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"clew/internal/atomicfile"
	"clew/internal/config"
)

type Project struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	AddedAt time.Time `json:"added_at"`
}

type Registry struct {
	mu    sync.Mutex
	path  string
	items []Project
}

func LoadRegistry() (*Registry, error) {
	root, err := config.Dir()
	if err != nil {
		return nil, err
	}
	r := &Registry{path: filepath.Join(root, "projects.json")}
	b, err := os.ReadFile(r.path)
	if os.IsNotExist(err) {
		return r, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &r.items); err != nil {
		// atomicfile rules out a torn write, so a parse failure means the file
		// was hand-edited/damaged. Returning the error would panic startup
		// (app.go must()), so set the broken file aside and start empty —
		// projects are recoverable by re-adding (makeID is path-deterministic).
		if _, rerr := atomicfile.SetAside(r.path); rerr != nil {
			// Both facts, or the user fixes the JSON and hits the rename
			// failure next launch with no idea why.
			return nil, fmt.Errorf("%s is invalid (%v) and could not be moved aside: %w", r.path, err, rerr)
		}
		log.Printf("clew: projects.json is invalid (%v); moved aside as projects.json.invalid (timestamped when one already exists), starting with no projects", err)
		r.items = nil
	}
	r.items = validEntries(r.items)
	return r, nil
}

// validEntries drops what a hand-edited projects.json can carry that the
// registry's methods assume away: an entry with no id or no path, and a second
// entry under an id already seen (Get and Remove act on the first match, so
// the duplicate would be unreachable yet listed). Each drop is logged; the file
// itself is rewritten only by the next Add/Remove, so nothing is lost silently.
func validEntries(items []Project) []Project {
	seen := map[string]bool{}
	out := items[:0:0]
	for _, p := range items {
		switch {
		case p.ID == "" || p.Path == "":
			log.Printf("clew: projects.json: skipping an entry with an empty id or path (%+v)", p)
			continue
		case seen[p.ID]:
			log.Printf("clew: projects.json: skipping a second entry for project id %q (%s)", p.ID, p.Path)
			continue
		}
		seen[p.ID] = true
		if p.Name == "" {
			p.Name = filepath.Base(p.Path)
		}
		out = append(out, p)
	}
	return out
}

func (r *Registry) save() error {
	b, err := json.MarshalIndent(r.items, "", "  ")
	if err != nil {
		return err
	}
	// 0600 like every other file the app writes: this one lists the absolute
	// path of every repo the user works on.
	return atomicfile.WriteFile(r.path, append(b, '\n'), 0o600)
}

var idClean = regexp.MustCompile(`[^a-z0-9]+`)

func makeID(path string) string {
	base := strings.Trim(idClean.ReplaceAllString(strings.ToLower(filepath.Base(path)), "-"), "-")
	sum := sha1.Sum([]byte(path))
	return base + "-" + hex.EncodeToString(sum[:])[:6]
}

// repoPath resolves a user-chosen directory to the absolute path the registry
// stores, refusing anything that is not a git working tree (a `.git` directory,
// or the `.git` FILE of a linked worktree — both run git; a bare repository has
// no tree for an agent to read).
func repoPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
		return "", fmt.Errorf("%s is not a git repository", abs)
	}
	return abs, nil
}

func (r *Registry) Add(path string) (Project, error) {
	abs, err := repoPath(path)
	if err != nil {
		return Project{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.items {
		if p.Path == abs {
			return p, nil
		}
	}
	p := Project{ID: makeID(abs), Name: filepath.Base(abs), Path: abs, AddedAt: time.Now()}
	// Disk first, memory after (the discipline SaveSettings follows): a failed
	// write must not leave the UI showing a project the next launch forgets.
	prev := r.items
	r.items = append(append([]Project(nil), prev...), p)
	if err := r.save(); err != nil {
		r.items = prev
		return Project{}, err
	}
	return p, nil
}

// Relocate points an existing project at a new path — the folder was moved or
// renamed — keeping its ID, and with it every stored report, read mark, pin
// and Q&A thread keyed on that id. Without this the only recourse was Remove +
// Add, which mints a NEW id (makeID hashes the path), so the history sat on
// disk unreachable while the picker said "No reports yet". The name follows
// the folder, as it did at Add; a path already registered under another
// project is refused rather than silently merged.
func (r *Registry) Relocate(id, path string) (Project, error) {
	abs, err := repoPath(path)
	if err != nil {
		return Project{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := -1
	for i, p := range r.items {
		if p.Path == abs && p.ID != id {
			return Project{}, fmt.Errorf("%s is already registered as project %q", abs, p.Name)
		}
		if p.ID == id {
			idx = i
		}
	}
	if idx < 0 {
		return Project{}, errors.New("project not found: " + id)
	}
	prev := r.items
	next := append([]Project(nil), prev...)
	next[idx].Path = abs
	next[idx].Name = filepath.Base(abs)
	r.items = next
	if err := r.save(); err != nil {
		r.items = prev
		return Project{}, err
	}
	return next[idx], nil
}

func (r *Registry) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, p := range r.items {
		if p.ID == id {
			prev := r.items
			r.items = append(append([]Project(nil), prev[:i]...), prev[i+1:]...)
			if err := r.save(); err != nil {
				r.items = prev
				return err
			}
			return nil
		}
	}
	return errors.New("project not found: " + id)
}

func (r *Registry) List() []Project {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Project, len(r.items))
	copy(out, r.items)
	// Name, then path, STABLE: two repos both named "api" would otherwise
	// swap places between refreshes under a name-only unstable sort — the
	// picker re-lists after every add and remove, and the head watcher's
	// ListProjects runs every 5s.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func (r *Registry) Get(id string) (Project, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.items {
		if p.ID == id {
			return p, nil
		}
	}
	return Project{}, errors.New("project not found: " + id)
}
