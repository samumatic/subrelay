// Package formats reads and writes the files other apps use for subscriptions.
package formats

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/samumatic/subrelay/internal/yt"
)

// MaxFile is the largest file worth reading; a NewPipe backup with a long
// watch history is the biggest that turns up.
const (
	MaxFile     = 64 << 20
	maxUnpacked = 512 << 20
	// A small file can unpack to, or be parsed into, far more than its size.
	maxTables = 256 << 20 // tables of one archive, unpacked
	maxNodes  = 300_000   // lists and objects, or tags
	maxValues = 2_000_000
	maxItems  = 50_000
	maxGroups = 100 // of one channel
	sqliteFor = 20 * time.Second
)

var errTooBig = errors.New("that file holds far more than a list of channels")

// Item is one channel found in a file. Ref is set instead of ID when the file
// only gives a handle or an old-style address that YouTube has to resolve.
type Item struct {
	ID     string   `json:"id,omitempty"`
	Ref    string   `json:"ref,omitempty"`
	Title  string   `json:"title,omitempty"`
	Groups []string `json:"groups,omitempty"`
}

// File is what a file turned out to be.
type File struct {
	App    string // place kind it comes from: newpipe, freetube, takeout, invidious, file
	Items  []Item
	Missed []string // entries that name no YouTube channel
}

// ErrNothing means the file was readable but holds no subscriptions.
var ErrNothing = errors.New("no YouTube channels found in that file")

var (
	reID       = regexp.MustCompile(`UC[\w-]{22}`)
	reIDInURL  = regexp.MustCompile(`(?:/channel/|channel_id=)(UC[\w-]{22})(?:[^\w-]|$)`)
	reYouTube  = regexp.MustCompile(`(?i)^(?:https?://)?(?:www\.|m\.|music\.)?youtube\.com/`)
	reBareLine = regexp.MustCompile(`^@[^\s/]{2,}$`)
)

type collector struct {
	file File
	at   map[string]int
	over bool // more than maxItems
}

func (c *collector) add(it Item) {
	if c.at == nil {
		c.at = map[string]int{}
	}
	key := it.ID + "\x00" + strings.ToLower(it.Ref)
	if i, ok := c.at[key]; ok { // listed again, usually once per group
		have := &c.file.Items[i]
		if have.Title == "" || have.Title == have.ID {
			have.Title = it.Title
		}
		for _, g := range it.Groups {
			if len(have.Groups) < maxGroups && !fold(have.Groups, g) {
				have.Groups = append(have.Groups, g)
			}
		}
		return
	}
	if len(c.file.Items) >= maxItems {
		c.over = true
		return
	}
	it.Groups = it.Groups[:min(len(it.Groups), maxGroups)]
	c.at[key] = len(c.file.Items)
	c.file.Items = append(c.file.Items, it)
}

func (c *collector) miss(what string) {
	if what = strings.TrimSpace(what); what != "" && len(c.file.Missed) < 200 {
		if len(what) > 300 {
			what = strings.ToValidUTF8(what[:300], "")
		}
		c.file.Missed = append(c.file.Missed, what)
	}
}

// address takes any way of writing a channel: an id, a feed or channel
// address, a handle.
func address(s string) (id, ref string) {
	s = strings.TrimSpace(s)
	if yt.IsChannelID(s) {
		return s, ""
	}
	if m := reIDInURL.FindStringSubmatch(s); m != nil {
		return m[1], ""
	}
	if reBareLine.MatchString(s) || reYouTube.MatchString(s) {
		return "", s
	}
	return "", ""
}

func fold(list []string, s string) bool {
	for _, x := range list {
		if strings.EqualFold(x, s) {
			return true
		}
	}
	return false
}

// Read recognises a file by its content; the name does not matter. tmpDir is
// where an SQLite database is unpacked to while it is read.
func Read(data []byte, tmpDir string) (File, error) {
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	c := &collector{}
	var err error
	switch {
	case len(data) == 0:
		return File{}, errors.New("that file is empty")
	case bytes.HasPrefix(data, []byte("PK\x03\x04")):
		err = c.zip(data, tmpDir)
	case bytes.HasPrefix(data, []byte("SQLite format 3\x00")):
		err = c.sqlite(bytes.NewReader(data), tmpDir)
	case data[0] == '<':
		err = c.opml(data)
	case data[0] == '{' || data[0] == '[':
		err = c.json(data)
	default:
		if !c.csv(data) {
			c.lines(data)
		}
	}
	if err == nil && c.over {
		err = errTooBig
	}
	if err != nil {
		return File{}, err
	}
	if len(c.file.Items) == 0 {
		return c.file, ErrNothing
	}
	return c.file, nil
}

// zip reads a NewPipe backup (newpipe.db inside) or a Google Takeout archive.
func (c *collector) zip(data []byte, tmpDir string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return errors.New("that ZIP file is damaged")
	}
	for _, f := range zr.File {
		if path.Base(f.Name) != "newpipe.db" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return errors.New("that ZIP file is damaged")
		}
		defer r.Close()
		return c.sqlite(r, tmpDir)
	}
	left := int64(maxTables)
	// Takeout translates its folder and file names, so every table is tried.
	for _, f := range zr.File {
		if !strings.EqualFold(path.Ext(f.Name), ".csv") || f.UncompressedSize64 > MaxFile {
			continue
		}
		r, err := f.Open()
		if err != nil {
			continue
		}
		body, err := io.ReadAll(io.LimitReader(r, min(MaxFile, left)))
		r.Close()
		if left -= int64(len(body)); left <= 0 {
			return errTooBig
		}
		if err == nil && c.csv(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf"))) {
			return nil
		}
	}
	return errors.New("no subscriptions in that ZIP file; SubRelay reads NewPipe backups and Google Takeout archives")
}

func (c *collector) sqlite(r io.Reader, tmpDir string) error {
	c.file.App = "newpipe"
	f, err := os.CreateTemp(tmpDir, "upload-*.db")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	n, err := io.Copy(f, io.LimitReader(r, maxUnpacked+1))
	f.Close()
	if err != nil || n > maxUnpacked {
		return errors.New("that backup is damaged or too large")
	}
	d, err := sql.Open("sqlite", "file:"+f.Name()+"?mode=ro&immutable=1")
	if err != nil {
		return err
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), sqliteFor)
	defer cancel()
	conn, err := d.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_LENGTH, 1<<20); err != nil {
		return err
	}
	if !plainTable(ctx, conn, "subscriptions") {
		return errors.New("that database is not a NewPipe backup")
	}
	rows, err := conn.QueryContext(ctx, `SELECT uid, service_id, coalesce(url, ''), coalesce(name, '') FROM subscriptions LIMIT ?`, maxItems+1)
	if err != nil {
		return errors.New("that database is not a NewPipe backup")
	}
	defer rows.Close()
	type sub struct {
		Item
		uid int64
	}
	var subs []sub
	n = 0
	for rows.Next() {
		if n++; n > maxItems {
			return errTooBig
		}
		var s sub
		var service int
		var url string
		if err := rows.Scan(&s.uid, &service, &url, &s.Title); err != nil {
			return errors.New("that backup is damaged")
		}
		if service != 0 { // SoundCloud, PeerTube and others
			c.miss(s.Title)
			continue
		}
		if s.ID, s.Ref = address(url); s.ID == "" && s.Ref == "" {
			c.miss(s.Title)
			continue
		}
		subs = append(subs, s)
	}
	if rows.Err() != nil {
		return errors.New("that backup is damaged")
	}
	rows.Close()
	groups := newPipeGroups(ctx, conn)
	for _, s := range subs {
		s.Groups = groups[s.uid]
		c.add(s.Item)
	}
	return nil
}

// plainTable reports that a table is really stored in the file. A made-up
// database can have a view, or a column that is computed, in its place, and
// those run whatever its maker wrote.
func plainTable(ctx context.Context, conn *sql.Conn, name string) bool {
	var tables, computed int
	err := conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND rootpage > 0 AND name = ?`, name).Scan(&tables)
	if err != nil || tables != 1 {
		return false
	}
	err = conn.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_xinfo(?) WHERE hidden != 0`, name).Scan(&computed)
	return err == nil && computed == 0
}

// newPipeGroups reads the groups of each subscription. Old backups have none.
func newPipeGroups(ctx context.Context, conn *sql.Conn) map[int64][]string {
	out := map[int64][]string{}
	if !plainTable(ctx, conn, "feed_group") || !plainTable(ctx, conn, "feed_group_subscription_join") {
		return out
	}
	names, order := map[int64]string{}, map[int64]int{}
	g, err := conn.QueryContext(ctx, `SELECT uid, name FROM feed_group ORDER BY sort_order LIMIT 1000`)
	if err != nil {
		return out
	}
	defer g.Close()
	for g.Next() {
		var uid int64
		var name string
		if g.Scan(&uid, &name) == nil {
			names[uid], order[uid] = name, len(order)
		}
	}
	g.Close()
	j, err := conn.QueryContext(ctx, `SELECT subscription_id, group_id FROM feed_group_subscription_join LIMIT ?`, maxValues)
	if err != nil {
		return out
	}
	defer j.Close()
	in := map[int64][]int64{}
	for j.Next() {
		var uid, group int64
		if j.Scan(&uid, &group) == nil && names[group] != "" && len(in[uid]) < maxGroups {
			in[uid] = append(in[uid], group)
		}
	}
	for uid, list := range in {
		slices.SortFunc(list, func(a, b int64) int { return cmp.Compare(order[a], order[b]) })
		for _, group := range list {
			out[uid] = append(out[uid], names[group])
		}
	}
	return out
}

type outline struct {
	Text     string    `xml:"text,attr"`
	Title    string    `xml:"title,attr,omitempty"`
	Type     string    `xml:"type,attr,omitempty"`
	XMLURL   string    `xml:"xmlUrl,attr,omitempty"`
	HTMLURL  string    `xml:"htmlUrl,attr,omitempty"`
	Children []outline `xml:"outline"`
}

type opmlDoc struct {
	XMLName xml.Name  `xml:"opml"`
	Version string    `xml:"version,attr"`
	Title   string    `xml:"head>title"`
	Body    []outline `xml:"body>outline"`
}

func (c *collector) opml(data []byte) error {
	c.file.App = "file"
	if bytes.Count(data, []byte("<")) > maxNodes {
		return errTooBig
	}
	var doc opmlDoc
	if err := xml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("that is not a valid OPML file: %w", err)
	}
	var walk func([]outline, string)
	walk = func(list []outline, group string) {
		for _, o := range list {
			name := o.Title
			if name == "" {
				name = o.Text
			}
			if o.XMLURL != "" {
				id, ref := address(o.XMLURL)
				if id == "" && ref == "" {
					c.miss(name)
				} else {
					it := Item{ID: id, Ref: ref, Title: name}
					if group != "" {
						it.Groups = []string{group}
					}
					c.add(it)
				}
			}
			if len(o.Children) > 0 {
				inner := name
				// Folders that wrap everything are not groups.
				if o.XMLURL != "" || name == "" || strings.EqualFold(name, "YouTube Subscriptions") || strings.EqualFold(name, "Subscriptions") {
					inner = group
				}
				walk(o.Children, inner)
			}
		}
	}
	walk(doc.Body, "")
	return nil
}

// csv reads Google Takeout's table in any language, and similar ones: every
// row that starts with a channel id or holds a channel address.
func (c *collector) csv(data []byte) bool {
	if bytes.Count(data, []byte(",")) > maxValues {
		return false
	}
	rd := csv.NewReader(bytes.NewReader(data))
	rd.FieldsPerRecord = -1
	rd.LazyQuotes = true
	rd.ReuseRecord = true
	found, columns, last := false, 0, ""
	for i := 0; ; i++ {
		row, err := rd.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			c.file, c.at, c.over = File{}, nil, false
			return false
		}
		if i == 0 {
			columns = len(row)
		}
		last = row[0]
		if len(row) < 2 {
			continue
		}
		var it Item
		for _, cell := range row {
			id, ref := address(cell)
			switch {
			case id != "" && it.ID == "":
				it.ID, it.Ref = id, ""
			case ref != "" && it.ID == "" && it.Ref == "":
				it.Ref = ref
			case id == "" && ref == "" && it.Title == "" && !strings.Contains(cell, "://"):
				it.Title = strings.TrimSpace(cell)
			}
		}
		if it.ID == "" && it.Ref == "" {
			if i > 0 {
				c.miss(strings.Join(row, " "))
			}
			continue
		}
		found = true
		c.add(it)
	}
	if !found {
		c.file.Missed = nil
		return false
	}
	c.file.App = "file"
	if columns == 3 && reID.MatchString(last) {
		c.file.App = "takeout"
	}
	return true
}

func (c *collector) lines(data []byte) {
	c.file.App = "file"
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if id, ref := address(line); id != "" || ref != "" {
			c.add(Item{ID: id, Ref: ref})
		} else if id := reID.FindString(line); id != "" { // "UC… Name" and the like
			c.add(Item{ID: id, Title: strings.Trim(strings.Replace(line, id, "", 1), " \t,;|-")})
		} else {
			c.miss(line)
		}
	}
}

// json reads the exports of FreeTube (one profile per line), NewPipe,
// LibreTube, Invidious, Piped, and SubRelay, and anything shaped like them.
func (c *collector) json(data []byte) error {
	c.file.App = "file"
	if bytes.Count(data, []byte("{"))+bytes.Count(data, []byte("[")) > maxNodes || bytes.Count(data, []byte(",")) > maxValues {
		return errTooBig
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	for {
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return errors.New("that is not a valid JSON file")
		}
		c.value(v, "", 0)
	}
}

var idKeys = []string{"channelId", "channel_id", "ucid", "authorId", "id", "_id", "url", "channelUrl", "authorUrl", "xmlUrl"}

func text(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

func (c *collector) value(v any, group string, depth int) {
	if depth > 8 {
		return
	}
	switch v := v.(type) {
	case string:
		if id, ref := address(v); id != "" || ref != "" {
			c.add(Item{ID: id, Ref: ref, Groups: groupList(group)})
		}
	case []any:
		for _, x := range v {
			c.value(x, group, depth+1)
		}
	case map[string]any:
		if service, ok := v["service_id"].(float64); ok {
			c.file.App = "newpipe"
			if service != 0 {
				c.miss(text(v, "name", "url"))
				return
			}
		}
		for _, k := range idKeys {
			id, ref := address(text(v, k))
			if id == "" && ref == "" {
				continue
			}
			it := Item{ID: id, Ref: ref, Title: text(v, "title", "name", "author", "channelName"), Groups: groupList(group)}
			for _, k := range []string{"groups", "tags"} {
				if list, ok := v[k].([]any); ok {
					for _, g := range list {
						if s, ok := g.(string); ok && s != "" && len(it.Groups) < maxGroups && !fold(it.Groups, s) {
							it.Groups = append(it.Groups, s)
						}
					}
				}
			}
			c.add(it)
			return
		}
		// Not a channel: look at the lists inside. Only known names, so that
		// watch histories and playlists in the same file stay out.
		inner := group
		if _, ok := v["bgColor"]; ok { // a FreeTube profile
			c.file.App = "freetube"
			if inner = text(v, "name"); text(v, "_id") == "allChannels" {
				inner = ""
			}
		} else if _, ok := v["preferences"]; ok {
			c.file.App = "invidious"
		} else if depth > 0 {
			if n := text(v, "name", "title"); n != "" { // a named list of channels
				inner = n
			}
		}
		for _, k := range []string{"subscriptions", "localSubscriptions", "channels", "channelIds", "items", "data", "lists", "groups", "channelGroups"} {
			if list, ok := v[k].([]any); ok {
				c.value(list, inner, depth+1)
			}
		}
	}
}

func groupList(g string) []string {
	if g == "" {
		return nil
	}
	return []string{g}
}
