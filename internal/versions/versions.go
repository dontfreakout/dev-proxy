// Package versions compares dev-proxy versions and reads Docker Hub tag lists.
package versions

import (
	"encoding/json"
	"strconv"
	"strings"
)

// IsPlain reports whether v is a plain X.Y.Z version: three groups of digits.
// "latest", "dev" and pre-releases such as 1.3.0-dev.1 are not plain.
func IsPlain(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}

type parsed struct {
	nums []int
	pre  bool // X.Y.Z-dev.N: older than X.Y.Z
	dev  int
}

// parse reads X.Y.Z or X.Y.Z-dev.N. An unparsable version is 0.0.0.
func parse(v string) parsed {
	base, suffix, hasSuffix := strings.Cut(v, "-")
	var p parsed
	if base == "" {
		return parsed{}
	}
	for _, s := range strings.Split(base, ".") {
		if s == "" || strings.Trim(s, "0123456789") != "" {
			return parsed{}
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return parsed{}
		}
		p.nums = append(p.nums, n)
	}
	if hasSuffix {
		p.pre = true
		parts := strings.Split(suffix, ".")
		if n, err := strconv.Atoi(parts[len(parts)-1]); err == nil {
			p.dev = n
		}
	}
	return p
}

// Compare returns -1, 0 or 1 when a is older than, equal to or newer than b.
// Missing numeric parts count as 0. X.Y.Z-dev.N is older than X.Y.Z and newer
// than X.Y.(Z-1). An unparsable version compares as 0.0.0.
func Compare(a, b string) int {
	pa, pb := parse(a), parse(b)
	n := max(len(pa.nums), len(pb.nums))
	for i := 0; i < n; i++ {
		var x, y int
		if i < len(pa.nums) {
			x = pa.nums[i]
		}
		if i < len(pb.nums) {
			y = pb.nums[i]
		}
		if x != y {
			return cmp(x, y)
		}
	}
	switch {
	case pa.pre && !pb.pre:
		return -1
	case !pa.pre && pb.pre:
		return 1
	}
	return cmp(pa.dev, pb.dev)
}

func cmp(x, y int) int {
	if x < y {
		return -1
	}
	if x > y {
		return 1
	}
	return 0
}

// NewestStable reads a Docker Hub v2 tag list (results[].name) and returns the
// highest plain X.Y.Z tag, or "" when there is none or the JSON is invalid.
func NewestStable(tagsJSON []byte) string {
	var doc struct {
		Results []struct {
			Name string `json:"name"`
		} `json:"results"`
	}
	if err := json.Unmarshal(tagsJSON, &doc); err != nil {
		return ""
	}
	newest := ""
	for _, r := range doc.Results {
		if !IsPlain(r.Name) {
			continue
		}
		if newest == "" || Compare(r.Name, newest) > 0 {
			newest = r.Name
		}
	}
	return newest
}
