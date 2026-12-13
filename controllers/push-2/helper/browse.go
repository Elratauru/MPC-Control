package main

// The folders of the MPC's drives, for the Push 2 script's Browse page. A controller script can
// load a file into the MPC's project, but it can't list a folder. So while its Browse page is
// open the script names the folder it wants in its state ("browse": an id and a path), and this
// program writes what is in that folder to a file in the MPC's memory-only /tmp, as Lua, because
// loadfile is the one way a script can read a file:
//
//	return { id = 7, path = "/media/Drive/Kits", name = "Kits", parent = "/media/Drive",
//	  entries = {
//	    { name = "Old", dir = true },
//	    { name = "Kick.wav" },
//	  } }
//
// The id is the request's, so that the script knows the answer from one to an earlier question.
// Asked for "" the answer is the list of places: the MPC's own drive, each drive plugged into it
// and the factory's content, each with its path. Only those places and what is inside them are
// ever listed: asked for anything else, the answer is the list of places.
//
// Only what the script could load is named: folders, and files of the kinds in browseKinds.
// Nothing is opened but the folder itself, and nothing is ever written to a drive.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	browseFile = "/tmp/push2-browse.lua"
	browseMost = 1000 // entries of one folder; the script is told when there were more
)

// browsePlace is somewhere Browse can start: a name for the list of places, and its folder.
type browsePlace struct{ name, path string }

// browsePlaces are the fixed places; every folder in browseDrives is one more, by its own name.
var (
	browsePlaces = []browsePlace{
		{"Internal", "/nvme"},
		{"Factory content", "/synths"},
		{"Factory tracks", "/usr/share/Akai/SME0/Factory Tracks"},
	}
	browseDrives = "/media"
)

// browseKinds are the endings of the files that are listed: what the Push 2 script can hand to
// the MPC to load (push2.lua has the same list, and is what decides). Samples, plugin presets,
// and tracks or programs. Not projects: loading one replaces the project that is open.
var browseKinds = map[string]bool{
	".wav": true, ".aif": true, ".aiff": true, ".mp3": true, ".flac": true, ".ogg": true,
	".xpl": true,
	".xtd": true, ".xty": true, ".xtp": true, ".xtk": true, ".xtm": true, ".xta": true, ".xtc": true, ".xpm": true,
}

// Browse is the script's question: what is in this folder? ("" asks for the places.)
type Browse struct {
	ID   int64  `json:"id"`
	Path string `json:"path"`
}

type browseEntry struct {
	name string
	dir  bool
	path string // only in the list of places, whose folders are not all in one folder
}

// folder is the answer.
type folder struct {
	id      int64
	path    string // "" for the list of places
	name    string
	parent  string // the folder above; "" for the list of places
	top     bool   // this is the list of places: there is nothing above it
	entries []browseEntry
	more    bool   // there were more than browseMost
	failed  string // why the folder could not be read, if it couldn't
}

// places lists where Browse can start, leaving out what this MPC doesn't have.
func places(fixed []browsePlace, drives string) []browsePlace {
	var out []browsePlace
	isDir := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && info.IsDir()
	}
	for i, p := range fixed {
		if isDir(p.path) {
			out = append(out, p)
		}
		if i == 0 { // the drives come after the MPC's own
			found, _ := os.ReadDir(drives)
			for _, d := range found {
				path := filepath.Join(drives, d.Name())
				if !strings.HasPrefix(d.Name(), ".") && isDir(path) {
					out = append(out, browsePlace{d.Name(), path})
				}
			}
		}
	}
	return out
}

// within says whether path is one of the places or inside one, and which. Links are followed
// first, so that a link on a drive can't lead out of it.
func within(path string, all []browsePlace) (string, *browsePlace) {
	if !filepath.IsAbs(path) {
		return "", nil
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(path))
	if err != nil {
		return "", nil
	}
	for i := range all {
		root, err := filepath.EvalSymlinks(all[i].path)
		if err != nil {
			continue
		}
		if real == root || strings.HasPrefix(real, root+string(filepath.Separator)) {
			return real, &all[i]
		}
	}
	return "", nil
}

// hidden names are never listed: dot files, and what a drive's file system keeps for itself.
func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || name == "System Volume Information" || name == "lost+found" ||
		name == "$RECYCLE.BIN"
}

// listFolder answers one question.
func listFolder(ask Browse, fixed []browsePlace, drives string) folder {
	all := places(fixed, drives)
	top := folder{id: ask.ID, name: "Places", top: true}
	for _, p := range all {
		top.entries = append(top.entries, browseEntry{name: p.name, dir: true, path: p.path})
	}
	if ask.Path == "" {
		return top
	}
	real, place := within(ask.Path, all)
	if place == nil {
		return top
	}
	out := folder{id: ask.ID, path: real, name: filepath.Base(real)}
	if root, _ := filepath.EvalSymlinks(place.path); real == root {
		out.name = place.name // the place's name, and above it the list of places
	} else {
		out.parent = filepath.Dir(real)
	}
	found, err := os.ReadDir(real)
	if err != nil {
		out.failed = "This folder can't be read"
		return out
	}
	var dirs, files []browseEntry
	for _, f := range found {
		name := f.Name()
		if hidden(name) {
			continue
		}
		dir := f.IsDir()
		if f.Type()&os.ModeSymlink != 0 { // a link: what it leads to, if that is inside a place
			target := filepath.Join(real, name)
			if inside, _ := within(target, all); inside == "" {
				continue
			}
			info, err := os.Stat(target)
			if err != nil {
				continue
			}
			dir = info.IsDir()
		}
		switch {
		case dir:
			dirs = append(dirs, browseEntry{name: name, dir: true})
		case f.Type().IsRegular() || f.Type()&os.ModeSymlink != 0:
			if browseKinds[strings.ToLower(filepath.Ext(name))] {
				files = append(files, browseEntry{name: name})
			}
		}
	}
	for _, list := range [][]browseEntry{dirs, files} {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := strings.ToLower(list[i].name), strings.ToLower(list[j].name)
			return a < b || (a == b && list[i].name < list[j].name)
		})
	}
	out.entries = append(dirs, files...)
	if len(out.entries) > browseMost {
		out.entries, out.more = out.entries[:browseMost], true
	}
	return out
}

// folderLua is the answer as the script reads it: Lua that returns a table.
func folderLua(f folder) []byte {
	var b bytes.Buffer
	b.WriteString("-- A folder of the MPC's, listed by the Push 2's display helper for the Push 2 script.\n")
	fmt.Fprintf(&b, "return { id = %d, path = %s, name = %s", f.id, luaString(f.path), luaString(f.name))
	if !f.top {
		fmt.Fprintf(&b, ", parent = %s", luaString(f.parent))
	}
	if f.more {
		b.WriteString(", more = true")
	}
	if f.failed != "" {
		fmt.Fprintf(&b, ", failed = %s", luaString(f.failed))
	}
	b.WriteString(",\n  entries = {\n")
	for _, e := range f.entries {
		fmt.Fprintf(&b, "    { name = %s", luaString(e.name))
		if e.dir {
			b.WriteString(", dir = true")
		}
		if e.path != "" {
			fmt.Fprintf(&b, ", path = %s", luaString(e.path))
		}
		b.WriteString(" },\n")
	}
	b.WriteString("  } }\n")
	return b.Bytes()
}

// browser answers the script's questions, one at a time and apart from the drawing: a drive
// can be slow, and the display must not wait for it.
type browser struct {
	asked chan Browse
	last  Browse
}

// startBrowser makes the browser and keeps it going until stop is closed.
func startBrowser(stop <-chan struct{}) *browser {
	b := &browser{asked: make(chan Browse, 1)}
	go func() {
		said := ""
		for {
			select {
			case <-stop:
				os.Remove(browseFile)
				return
			case ask := <-b.asked:
				text := folderLua(listFolder(ask, browsePlaces, browseDrives))
				err := os.WriteFile(browseFile+".new", text, 0o644)
				if err == nil {
					err = os.Rename(browseFile+".new", browseFile) // in one step: never half a file
				}
				if err != nil && err.Error() != said {
					said = err.Error()
					fmt.Println("browse: the folder could not be written:", err)
				}
			}
		}
	}()
	return b
}

// set takes a new state from the script: a question in it that was not asked before is asked.
// Only the newest waits, if the one before is still being answered.
func (b *browser) set(s *State) {
	if s == nil || !s.Alive || s.Browse == nil || *s.Browse == b.last {
		return
	}
	b.last = *s.Browse
	select {
	case <-b.asked: // an older question nobody is waiting for any more
	default:
	}
	select {
	case b.asked <- b.last:
	default:
	}
}

// printFolder is "push2-helper browse [-path FOLDER]": the answer the script would be given, to
// check on an MPC what is listed.
func printFolder(path string) error {
	_, err := os.Stdout.Write(folderLua(listFolder(Browse{ID: 1, Path: path}, browsePlaces, browseDrives)))
	return err
}
