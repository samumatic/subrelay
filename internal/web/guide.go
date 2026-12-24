package web

import "github.com/samumatic/subrelay/internal/places"

// Guide is what a person needs to know about a kind of place.
type Guide struct {
	places.Kind
	Glyph string
	Blurb string
	Also  string // other apps that use the same files
	Get   []string
	Give  []string
	Have  bool // the user already has one
}

var guides = map[string]Guide{
	"youtube":   {Blurb: "Your real account, both ways, through Google's official interface."},
	"tubeshelf": {Blurb: "Both ways. Its lists become groups here."},
	"invidious": {Blurb: "Your account on any Invidious server, both ways."},
	"newpipe": {Blurb: "By file, in two taps on the phone.", Also: "Also right for Tubular and PipePipe.",
		Get:  []string{"In NewPipe open Subscriptions and tap the menu in the corner.", "Choose Export to, then File.", "Drop the file here, or share it to SubRelay from the phone."},
		Give: []string{"Download the file on the phone.", "In NewPipe open Subscriptions and tap the menu in the corner.", "Choose Import from, then Previous export, and pick the file."}},
	"freetube": {Blurb: "By file, with profiles as groups.",
		Get:  []string{"In FreeTube open Settings, Data Settings.", "Choose Export Subscriptions, then the .db format.", "Drop the file here."},
		Give: []string{"Download the file.", "In FreeTube open Settings, Data Settings.", "Choose Import Subscriptions and pick the file."}},
	"libretube": {Blurb: "By file, in LibreTube's NewPipe format.",
		Get:  []string{"In LibreTube open Settings, Backup and restore.", "Choose Export subscriptions, in the NewPipe format.", "Drop the file here, or share it to SubRelay from the phone."},
		Give: []string{"Download the file on the phone.", "In LibreTube open Settings, Backup and restore.", "Choose Import subscriptions, in the NewPipe format, and pick the file."}},
	"takeout": {Blurb: "Without a Google project: a Takeout file in, one tap per channel out.",
		Get: []string{"Open takeout.google.com and deselect everything.", "Select YouTube and YouTube Music, and under All YouTube data included only subscriptions.", "Drop the ZIP here when Google has sent it."}},
	"reader": {Blurb: "A private link with the whole list, for FreshRSS, Miniflux and other readers."},
}

func guide(kind string) (Guide, bool) {
	k, ok := places.KindOf(kind)
	g := guides[kind]
	g.Kind, g.Glyph = k, glyph(kind)
	return g, ok
}

// offers lists the places a user can add.
func offers(have []*PlaceView) []Guide {
	var out []Guide
	for _, k := range places.Kinds {
		g, _ := guide(k.ID)
		for _, v := range have {
			g.Have = g.Have || v.Kind.ID == k.ID
		}
		out = append(out, g)
	}
	return out
}
