// Package relay holds the list of channels a person follows and keeps the
// places that have a copy of it in step.
package relay

import (
	"slices"
	"strings"
)

// Known is what SubRelay remembers about one channel at a place.
type Known struct {
	Groups  []string
	Present bool // false: the place held it once and removed it
	Offered bool // only in a file made for the place, and in none from it since
}

// Rules say which changes travel between the list and a place.
type Rules struct {
	Pull     bool // changes made at the place come here
	Push     bool // changes made here go to the place
	Removals bool // unsubscribing travels too
	Groups   bool // the place tells us its groups
}

// Plan is what a sync has to do. All slices are sorted by channel id.
type Plan struct {
	Add        []string            // new at the place: follow it here
	Remove     []string            // removed at the place: unfollow it here
	GroupAdd   map[string][]string // channel id to groups it gained at the place
	GroupDrop  map[string][]string
	SendAdd    []string // new here: subscribe at the place
	SendRemove []string // removed here: unsubscribe at the place
}

// Merge compares the list, the place, and what the place held last time. The
// memory is what tells "removed there" from "added here": both look the same
// when only the two current lists are compared.
func Merge(known map[string]Known, local, remote map[string][]string, r Rules) Plan {
	p := Plan{GroupAdd: map[string][]string{}, GroupDrop: map[string][]string{}}
	for id, groups := range remote {
		k, wasKnown := known[id]
		lg, here := local[id]
		switch {
		case here:
			if r.Pull && r.Groups {
				if add := without(groups, append(slices.Clone(k.Groups), lg...)); len(add) > 0 {
					p.GroupAdd[id] = add
				}
				if drop := both(without(k.Groups, groups), lg); wasKnown && len(drop) > 0 {
					p.GroupDrop[id] = drop
				}
			}
		case wasKnown && k.Present: // unfollowed here since
			if r.Push && r.Removals {
				p.SendRemove = append(p.SendRemove, id)
			}
		default: // followed there since, or again
			if r.Pull {
				p.Add = append(p.Add, id)
			}
		}
	}
	for id := range local {
		if _, there := remote[id]; there {
			continue
		}
		k, wasKnown := known[id]
		switch {
		case !wasKnown: // followed here since
			if r.Push {
				p.SendAdd = append(p.SendAdd, id)
			}
		case !r.Pull: // the place only mirrors the list
			if r.Push {
				p.SendAdd = append(p.SendAdd, id)
			}
		case r.Removals && k.Present: // unfollowed there since
			p.Remove = append(p.Remove, id)
		}
	}
	slices.Sort(p.Add)
	slices.Sort(p.Remove)
	slices.Sort(p.SendAdd)
	slices.Sort(p.SendRemove)
	return p
}

// TooMuch reports that a sync would remove so many channels from the list that
// a broken or emptied place is more likely than a person unsubscribing.
func (p Plan) TooMuch(known map[string]Known, remote int) bool {
	held := 0
	for _, k := range known {
		if k.Present {
			held++
		}
	}
	n := len(p.Remove)
	return n > 0 && (remote == 0 || n > max(5, held/5))
}

func has(list []string, s string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, s) })
}

func without(list, drop []string) []string {
	var out []string
	for _, s := range list {
		if !has(drop, s) && !has(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func both(a, b []string) []string {
	var out []string
	for _, s := range a {
		if has(b, s) {
			out = append(out, s)
		}
	}
	return out
}
