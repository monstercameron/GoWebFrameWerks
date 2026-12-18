//go:build !js || !wasm

package main

import (
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// apiSemVer represents a parsed Major.Minor.Patch version for Elm-style
// Tier-1 API compatibility enforcement.
type apiSemVer struct {
	Major int
	Minor int
	Patch int
}

func (v apiSemVer) String() string {
	return fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
}

func parseAPISemVer(raw string) (apiSemVer, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return apiSemVer{}, errors.New("empty version")
	}
	if strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		s = s[1:]
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return apiSemVer{}, fmt.Errorf("invalid SemVer %q: expected vX.Y.Z", raw)
	}
	nums := [3]int{}
	for i, p := range parts {
		if p == "" || !isAllDigits(p) {
			return apiSemVer{}, fmt.Errorf("invalid SemVer %q: expected numeric major.minor.patch", raw)
		}
		if len(p) > 1 && p[0] == '0' {
			return apiSemVer{}, fmt.Errorf("invalid SemVer %q: leading zero in %q", raw, p)
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return apiSemVer{}, fmt.Errorf("invalid SemVer %q: %v", raw, err)
		}
		nums[i] = n
	}
	return apiSemVer{Major: nums[0], Minor: nums[1], Patch: nums[2]}, nil
}

type semVerBump string

const (
	bumpDowngrade semVerBump = "DOWNGRADE"
	bumpNone      semVerBump = "NONE"
	bumpPatch     semVerBump = "PATCH"
	bumpMinor     semVerBump = "MINOR"
	bumpMajor     semVerBump = "MAJOR"
)

func classifySemVerBump(base, release apiSemVer) semVerBump {
	if release.Major > base.Major {
		return bumpMajor
	}
	if release.Major < base.Major {
		return bumpDowngrade
	}
	if release.Minor > base.Minor {
		return bumpMinor
	}
	if release.Minor < base.Minor {
		return bumpDowngrade
	}
	if release.Patch > base.Patch {
		return bumpPatch
	}
	if release.Patch < base.Patch {
		return bumpDowngrade
	}
	return bumpNone
}

func elmSemVerHeader(label string) string {
	const width = 76
	prefix := "-- " + label + " "
	pad := width - len(prefix)
	if pad < 3 {
		pad = 3
	}
	return prefix + strings.Repeat("-", pad)
}

// enforceTier1SemVer evaluates breaking and additive Tier-1 API changes
// against Elm-style SemVer rules, prints a concise summary table to stdout,
// and returns a detailed Elm-style error if the version bump is insufficient.
func enforceTier1SemVer(base, release apiSemVer, breaking, added []string, stdout io.Writer) error {
	bump := classifySemVerBump(base, release)
	allowsBreaking := bump == bumpMajor
	allowsAdditive := bump == bumpMajor || bump == bumpMinor

	breakingAllowance := "no (requires MAJOR)"
	if allowsBreaking {
		breakingAllowance = "yes (MAJOR)"
	}
	additiveAllowance := "no (requires MINOR+)"
	if allowsAdditive {
		additiveAllowance = fmt.Sprintf("yes (%s)", bump)
	}

	fmt.Fprintf(stdout, "API SemVer Check (%s -> %s, bump: %s)\n", base, release, bump)
	fmt.Fprintf(stdout, "%-16s %6s  %s\n", "CHANGE", "COUNT", "ALLOWED BY BUMP")
	fmt.Fprintf(stdout, "%s\n", strings.Repeat("-", 48))
	fmt.Fprintf(stdout, "%-16s %6d  %s\n", "Breaking", len(breaking), breakingAllowance)
	fmt.Fprintf(stdout, "%-16s %6d  %s\n", "Additive", len(added), additiveAllowance)

	if bump == bumpDowngrade {
		return fmt.Errorf("%s\n\nRelease version %s is lower than base version %s.\n\nHow to fix:\n  - Specify a release version >= %s.",
			elmSemVerHeader("API VERSION DOWNGRADE"), release, base, base)
	}

	var sections []string
	if len(breaking) > 0 && !allowsBreaking {
		nextMajor := apiSemVer{Major: base.Major + 1, Minor: 0, Patch: 0}
		var b strings.Builder
		b.WriteString(elmSemVerHeader("API BREAKING CHANGE (MAJOR bump required)"))
		fmt.Fprintf(&b, "\n\nThis release removes or changes %d exported Tier-1 API symbol(s),\nwhich is not allowed in a %s bump (%s -> %s).\n\nBreaking symbols:\n",
			len(breaking), bump, base, release)
		for _, sym := range breaking {
			fmt.Fprintf(&b, "  - %s\n", sym)
		}
		fmt.Fprintf(&b, "\nHow to fix:\n  - Bump the release version to %s (MAJOR), OR\n  - Restore the removed/changed symbols to stay backwards-compatible.", nextMajor)
		sections = append(sections, b.String())
	}

	if len(added) > 0 && !allowsAdditive {
		nextMinor := apiSemVer{Major: base.Major, Minor: base.Minor + 1, Patch: 0}
		var b strings.Builder
		b.WriteString(elmSemVerHeader("API ADDITIVE CHANGE (MINOR bump required)"))
		fmt.Fprintf(&b, "\n\nThis release adds %d new exported Tier-1 API symbol(s),\nwhich is not allowed in a %s bump (%s -> %s).\n\nAdditive symbols:\n",
			len(added), bump, base, release)
		for _, sym := range added {
			fmt.Fprintf(&b, "  - %s\n", sym)
		}
		fmt.Fprintf(&b, "\nHow to fix:\n  - Bump the release version to %s (MINOR), OR\n  - Remove or unexport the newly added symbols for this patch release.", nextMinor)
		sections = append(sections, b.String())
	}

	if len(sections) > 0 {
		return errors.New(strings.Join(sections, "\n\n"))
	}
	return nil
}
