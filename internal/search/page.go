// Package search prepares word-level handwriting records for the tablet's local index.
package search

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ddvk/rmfakecloud/internal/hwr"
	rmscene "github.com/ghchinoy/go-rmscene"
	"github.com/google/uuid"
)

type Page struct {
	Type        string            `json:"type"`
	AuthorMap   map[uint16]string `json:"authorMap"`
	Handwritten struct {
		Content     string `json:"content"`
		MainStrokes struct {
			Resolution string     `json:"resolution"`
			Strokes    [][]string `json:"strokes"`
		} `json:"mainStrokes"`
	} `json:"handwritten"`
}

type stroke struct {
	id rmscene.CrdtID
	X  []float64 `json:"x"`
	Y  []float64 `json:"y"`
}

// v6 page coordinates use a centered x axis at the original tablet's scale.
const dpi = 226

func readInk(r io.ReadSeeker) (*Page, []stroke, error) {
	blocks, err := rmscene.ReadBlocks(r)
	if err != nil {
		return nil, nil, err
	}
	page := &Page{Type: "DocumentType", AuthorMap: make(map[uint16]string)}
	page.Handwritten.MainStrokes.Resolution = "word"
	page.Handwritten.MainStrokes.Strokes = [][]string{}
	for _, block := range blocks {
		switch b := block.(type) {
		case *rmscene.AuthorIDsBlock:
			for author, value := range b.AuthorUUIDs {
				id, err := uuid.Parse(value)
				if err != nil {
					return nil, nil, err
				}
				// Undo rmscene's little-endian UUID formatting exactly once.
				slices.Reverse(id[:4])
				slices.Reverse(id[4:6])
				slices.Reverse(id[6:8])
				page.AuthorMap[author] = id.String()
			}
		case *rmscene.UnreadableBlock:
			switch b.BlockType() {
			case rmscene.BlockTypeAuthorIDs, rmscene.BlockTypeSceneLineItem, rmscene.BlockTypeSceneGroupItem, rmscene.BlockTypeTreeNode:
				return nil, nil, errors.New("unreadable ink block")
			}
		}
	}
	tree := rmscene.NewSceneTree()
	if err := rmscene.BuildTree(tree, blocks); err != nil {
		return nil, nil, err
	}
	var ink []stroke
	seen := make(map[*rmscene.Group]bool)
	var walk func(*rmscene.Group) error
	walk = func(g *rmscene.Group) error {
		if seen[g] || !g.Visible.Value {
			return nil
		}
		seen[g] = true
		keys, err := g.Children.Keys()
		if err != nil {
			return err
		}
		for _, key := range keys {
			item, ok := g.Children.Get(key)
			if !ok || !item.HasValue || item.DeletedLength != 0 {
				continue
			}
			switch v := item.Value.(type) {
			case *rmscene.Group:
				if err := walk(v); err != nil {
					return err
				}
			case *rmscene.Line:
				if v.Tool.IsEraser() || v.Tool.IsHighlighter() || len(v.Points) == 0 {
					continue
				}
				if page.AuthorMap[uint16(key.Part1)] == "" {
					return errors.New("missing ink author")
				}
				s := stroke{id: key}
				for _, p := range v.Points {
					s.X = append(s.X, float64(p.X)+702)
					s.Y = append(s.Y, float64(p.Y))
				}
				ink = append(ink, s)
			}
		}
		return nil
	}
	err = walk(tree.Root)
	return page, ink, err
}

type word struct {
	Label string   `json:"label"`
	Items []stroke `json:"items"`
}

// Unlike every other recognition error, this one says nothing about the page.
var errProvider = errors.New("recognition provider failed")

// Statuses that reject this request's ink rather than the caller or the service.
var rejected = []int{http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity}

func recognize(ctx context.Context, client *hwr.HWRClient, lang string, page *Page, ink []stroke) error {
	if len(ink) == 0 {
		return nil
	}
	data, err := json.Marshal(map[string]any{
		"xDPI": dpi, "yDPI": dpi, "contentType": "Text",
		"configuration": map[string]any{
			"lang": lang,
			"export": map[string]any{"jiix": map[string]any{
				"strokes": true, "text": map[string]bool{"words": true, "chars": true},
			}},
		},
		"strokeGroups": []map[string]any{{"strokes": ink}},
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	body, err := client.SendRawRequest(ctx, data, 32<<20)
	var status hwr.StatusError
	if errors.As(err, &status) && slices.Contains(rejected, status.Code) {
		return err
	}
	if err != nil {
		return errors.Join(errProvider, err)
	}
	var result struct {
		Type  string `json:"type"`
		Label string `json:"label"`
		Words []word `json:"words"`
		Chars []word `json:"chars"`
	}
	// A proxy's error page is not the recognizer's verdict on this ink.
	if err := json.Unmarshal(body, &result); err != nil {
		return errors.Join(errProvider, err)
	}
	if result.Words == nil {
		if result.Type != "Text" && result.Label == "" {
			return errors.Join(errProvider, errors.New("not a JIIX document"))
		}
		return errors.New("missing JIIX words")
	}
	// Some recognizers group both sides of a hyphen into one word. Only
	// character-level ink can disambiguate the two sets of references then.
	parts := result.Words
	for _, w := range parts {
		if len(strings.FieldsFunc(w.Label, separator)) > 1 {
			parts = result.Chars
			break
		}
	}
	ranges, err := mapWords(result.Label, parts, ink)
	if err != nil {
		return err
	}
	page.Handwritten.Content = result.Label
	page.Handwritten.MainStrokes.Strokes = ranges
	return nil
}

// The tablet's unicode61 tokenizer includes punctuation and symbols except '-'.
func separator(r rune) bool {
	return r == '-' || !unicode.In(r, unicode.L, unicode.M, unicode.N, unicode.Cf, unicode.Co, unicode.P, unicode.S)
}

var errMapping = errors.New("cannot unambiguously map JIIX ink to words")

// Align in reading order, not by looking up word strings: repeated words and
// separately recognized punctuation must keep their own original ink.
func mapWords(label string, parts []word, ink []stroke) ([][]string, error) {
	out := [][]string{}
	var ids []rmscene.CrdtID
	flush := func() {
		if len(ids) > 0 {
			out = append(out, strokeRanges(ids))
			ids = nil
		}
	}
	for _, part := range parts {
		text := strings.TrimFunc(part.Label, separator)
		if text == "" {
			continue
		}
		if rest := strings.TrimLeftFunc(label, separator); rest != label {
			flush()
			label = rest
		}
		if !strings.HasPrefix(label, text) || len(part.Items) == 0 || strings.IndexFunc(text, separator) >= 0 {
			return nil, errMapping
		}
		label = label[len(text):]
		for _, item := range part.Items {
			id, ok := matchStroke(item, ink)
			if !ok {
				return nil, errMapping
			}
			ids = append(ids, id)
		}
	}
	flush()
	if strings.TrimFunc(label, separator) != "" {
		return nil, errMapping
	}
	return out, nil
}

// JIIX returns model coordinates in millimeters, not the input pixels or
// CRDT IDs. Require a unique trajectory, allowing only float rounding.
func matchStroke(item stroke, ink []stroke) (rmscene.CrdtID, bool) {
	var id rmscene.CrdtID
	found := false
	if len(item.X) == 0 || len(item.X) != len(item.Y) {
		return id, false
	}
next:
	for _, s := range ink {
		if len(s.X) != len(item.X) {
			continue
		}
		for i, x := range s.X {
			if math.Abs(x*25.4/dpi-item.X[i]) > 0.001 || math.Abs(s.Y[i]*25.4/dpi-item.Y[i]) > 0.001 {
				continue next
			}
		}
		if found {
			return id, false
		}
		id, found = s.id, true
	}
	return id, found
}

func strokeRanges(ids []rmscene.CrdtID) []string {
	slices.SortFunc(ids, func(a, b rmscene.CrdtID) int {
		if a.Part1 != b.Part1 {
			return int(a.Part1) - int(b.Part1)
		}
		return cmp.Compare(a.Part2, b.Part2)
	})
	var ranges []string
	for ids = slices.Compact(ids); len(ids) > 0; {
		first := ids[0]
		n := 1
		for n < len(ids) && ids[n].Part1 == first.Part1 && ids[n].Part2 == first.Part2+uint64(n) {
			n++
		}
		ranges = append(ranges, fmt.Sprintf("%d:%d;%d", first.Part1, first.Part2, n))
		ids = ids[n:]
	}
	return ranges
}
