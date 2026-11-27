package main

import (
	"fmt"
	"sort"
	"strings"

	"tssh/internal/tabby"
)

type namedProfile struct {
	profile  tabby.Profile
	selector string
	index    int
}

func makeProfileList(profiles []tabby.Profile) []namedProfile {
	nameCount := make(map[string]int)
	for _, p := range profiles {
		nameCount[p.Name]++
	}
	list := make([]namedProfile, 0, len(profiles))
	for i, p := range profiles {
		sel := p.Name
		if nameCount[p.Name] > 1 && p.GroupName != "" {
			sel = p.GroupName + "/" + p.Name
		}
		list = append(list, namedProfile{profile: p, selector: displayName(sel), index: i})
	}

	// Reserve unique literal names. If a group-qualified name collides with
	// another profile, give that entry a disambiguated selector instead.
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if (nameCount[a.profile.Name] == 1) != (nameCount[b.profile.Name] == 1) {
			return nameCount[a.profile.Name] == 1
		}
		if a.selector != b.selector {
			return a.selector < b.selector
		}
		return a.profile.ID < b.profile.ID
	})
	used := make(map[string]bool)
	selectorCount := make(map[string]int)
	for _, p := range list {
		selectorCount[p.selector]++
	}
	for i := range list {
		p := &list[i]
		if (nameCount[p.profile.Name] > 1 && (p.selector == displayName(p.profile.Name) || selectorCount[p.selector] > 1)) || used[p.selector] {
			base := p.selector
			for n := 1; ; n++ {
				candidate := fmt.Sprintf("%s [%d]", base, n)
				if selectorCount[candidate] == 0 && !used[candidate] {
					p.selector = candidate
					break
				}
			}
		}
		used[p.selector] = true
	}
	sort.Slice(list, func(i, j int) bool { return list[i].selector < list[j].selector })
	return list
}

func findProfile(profiles []namedProfile, name string) (*tabby.Profile, error) {
	p, err := findNamedProfile(profiles, name)
	if err != nil {
		return nil, err
	}
	return &p.profile, nil
}

func findNamedProfile(profiles []namedProfile, name string) (*namedProfile, error) {
	for _, p := range profiles {
		if p.selector == name {
			return &p, nil
		}
	}
	var matches []string
	var match *namedProfile
	for _, p := range profiles {
		if p.profile.Name == name {
			match = &p
			matches = append(matches, fmt.Sprintf("%q", p.selector))
		}
	}
	if len(matches) == 1 {
		return match, nil
	}
	if len(matches) > 1 {
		return nil, fmt.Errorf("SSH profile name %q is ambiguous; use one of: %s", name, strings.Join(matches, ", "))
	}
	return nil, fmt.Errorf("SSH profile %q not found; run tssh --list", name)
}
