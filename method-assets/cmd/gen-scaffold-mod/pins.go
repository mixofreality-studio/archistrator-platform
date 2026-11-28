package main

import (
	"bufio"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// platformPrefix is the import prefix of the platform's module family; only requires under
// it are pins the scaffold must keep current (ISS-035-1).
const platformPrefix = "github.com/mixofreality-studio/archistrator-platform/"

// PlatformPins returns every platform-module require (direct and // indirect) in a go.mod
// as module path -> version. Non-platform requires are ignored.
//
// ISS-035-1: the scaffold once shipped temporal v0.2.0 and github v0.1.6 (inherited
// through scenariohost) long after v0.3.0 of both were released, and the bench's pinSkew
// provenance check refused the launch. This parser is half of the gate that stops
// gen-scaffold-mod writing such a scaffold.
func PlatformPins(goMod string) map[string]string {
	pins := map[string]string{}
	inBlock := false
	sc := bufio.NewScanner(strings.NewReader(goMod))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "//"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		switch {
		case line == "require (":
			inBlock = true
			continue
		case line == ")":
			inBlock = false
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimSpace(strings.TrimPrefix(line, "require "))
		case !inBlock:
			continue
		}
		f := strings.Fields(line)
		if len(f) == 2 && strings.HasPrefix(f[0], platformPrefix) {
			pins[f[0]] = f[1]
		}
	}
	return pins
}

// StalePin is a pin the scaffold must not be written with.
type StalePin struct {
	Module string
	Pinned string
	// Newest is the newest release tag of the module; empty when the module has no tags.
	Newest string
	// Unverified is set when the pinned version's own tag is absent from the tag list
	// (shallow or tagless checkout, or an unreleased pin), so currency cannot be checked.
	Unverified bool
}

func (s StalePin) String() string {
	if s.Unverified {
		return fmt.Sprintf("%s pinned at %s: its tag is not in the tag list (newest known: %q), cannot verify", s.Module, s.Pinned, s.Newest)
	}
	return fmt.Sprintf("%s pinned at %s but %s is released", s.Module, s.Pinned, s.Newest)
}

// StalePins returns, in module order, every pin for which a strictly newer release tag of
// the same module exists, plus every pin whose own tag is absent from tags (unverifiable).
// tags are repository tag names of the form "<module dir>/vX.Y.Z"; prerelease tags never
// count as newer. Pure: no git, no network.
func StalePins(pins map[string]string, tags []string) []StalePin {
	released := releasedVersions(tags)
	var out []StalePin
	for mod, pinned := range pins {
		if !strings.HasPrefix(mod, platformPrefix) {
			continue
		}
		if sp, bad := checkPin(mod, pinned, released[mod]); bad {
			out = append(out, sp)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Module < out[j].Module })
	return out
}

// releasedVersions indexes plain-release tags as module path -> version string -> parsed.
func releasedVersions(tags []string) map[string]map[string]semver {
	released := map[string]map[string]semver{}
	for _, t := range tags {
		i := strings.LastIndex(t, "/")
		if i < 0 {
			continue
		}
		v, ok := parseSemver(t[i+1:])
		if !ok {
			continue
		}
		mod := platformPrefix + t[:i]
		if released[mod] == nil {
			released[mod] = map[string]semver{}
		}
		released[mod][t[i+1:]] = v
	}
	return released
}

// checkPin reports whether one pin is stale or unverifiable against its module's releases.
func checkPin(mod, pinned string, versions map[string]semver) (StalePin, bool) {
	var newestName string
	var newest semver
	for name, v := range versions {
		if newestName == "" || newest.less(v) {
			newestName, newest = name, v
		}
	}
	pv, ok := versions[pinned]
	if !ok {
		return StalePin{Module: mod, Pinned: pinned, Newest: newestName, Unverified: true}, true
	}
	if pv.less(newest) {
		return StalePin{Module: mod, Pinned: pinned, Newest: newestName}, true
	}
	return StalePin{}, false
}

type semver [3]int

func (a semver) less(b semver) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// parseSemver accepts only plain release versions vX.Y.Z; prerelease and build suffixes
// are rejected so they are never counted.
func parseSemver(s string) (semver, bool) {
	var v semver
	rest, ok := strings.CutPrefix(s, "v")
	if !ok {
		return v, false
	}
	parts := strings.Split(rest, ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p != strconv.Itoa(n) {
			return v, false
		}
		v[i] = n
	}
	return v, true
}
