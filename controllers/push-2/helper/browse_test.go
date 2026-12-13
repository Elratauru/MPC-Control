package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tree makes files (and, for a name ending in "/", folders) under a new folder.
func tree(t *testing.T, names ...string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		path := filepath.Join(root, name)
		dir := path
		if !strings.HasSuffix(name, "/") {
			dir = filepath.Dir(path)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(name, "/") {
			if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func names(f folder) string {
	var out []string
	for _, e := range f.entries {
		name := e.name
		if e.dir {
			name += "/"
		}
		out = append(out, name)
	}
	return strings.Join(out, " ")
}

func TestListFolder(t *testing.T) {
	root := tree(t,
		"internal/Samples/kick.wav", "internal/Samples/Snare.WAV", "internal/Samples/notes.txt",
		"internal/Samples/.hidden.wav", "internal/Samples/Song.xpj", "internal/Samples/song.sxq",
		"internal/Samples/Zebra/", "internal/Samples/apples/", "internal/Samples/System Volume Information/",
		"internal/Samples/Kit.xtd", "internal/Samples/Kit_[TrackData]/a.wav", "internal/Samples/Lead.xpl",
		"internal/Samples/old.XPM", "internal/Samples/loop.mp3",
		"drives/Card/Kits/", "drives/.Trash/", "drives/file-not-a-drive",
		"outside/secret.wav")
	fixed := []browsePlace{{"Internal", root + "/internal"}, {"Factory content", root + "/no-such-folder"}}
	drives := root + "/drives"

	top := listFolder(Browse{ID: 3}, fixed, drives)
	if !top.top || top.id != 3 || top.path != "" || names(top) != "Internal/ Card/" {
		t.Errorf("the places: %+v", top)
	}
	if top.entries[0].path != root+"/internal" || top.entries[1].path != root+"/drives/Card" {
		t.Errorf("each place has its path: %+v", top.entries)
	}

	f := listFolder(Browse{ID: 4, Path: root + "/internal/Samples"}, fixed, drives)
	want := "apples/ Kit_[TrackData]/ Zebra/ kick.wav Kit.xtd Lead.xpl loop.mp3 old.XPM Snare.WAV"
	if names(f) != want {
		t.Errorf("folders first, then what can be loaded, each by name:\n got %s\nwant %s", names(f), want)
	}
	if f.id != 4 || f.path != root+"/internal/Samples" || f.name != "Samples" || f.parent != root+"/internal" || f.top {
		t.Errorf("the folder: %+v", f)
	}

	place := listFolder(Browse{ID: 5, Path: root + "/internal/"}, fixed, drives)
	if place.name != "Internal" || place.parent != "" || place.top || names(place) != "Samples/" {
		t.Errorf("a place goes by its own name, and above it are the places: %+v", place)
	}

	// Anything that is not in a place is answered with the places.
	for _, path := range []string{root + "/outside", root, "/", "/etc", root + "/internal/../outside",
		root + "/internal/Samples/../../outside", "internal", root + "/internal/none", root + "/drives"} {
		if got := listFolder(Browse{ID: 6, Path: path}, fixed, drives); !got.top || got.id != 6 {
			t.Errorf("%s: outside every place, so the places; got %+v", path, got)
		}
	}

	// A file is not a folder: the answer says so, and still says where it is.
	file := listFolder(Browse{ID: 7, Path: root + "/internal/Samples/kick.wav"}, fixed, drives)
	if file.failed == "" || len(file.entries) != 0 || file.parent != root+"/internal/Samples" {
		t.Errorf("a file: %+v", file)
	}
}

func TestListFolderLinks(t *testing.T) {
	root := tree(t, "drive/Kits/kick.wav", "drive/real.wav", "outside/secret.wav")
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(root, "drive", name)); err != nil {
			t.Skip("no links here:", err)
		}
	}
	link(root+"/outside", "out")
	link(root+"/outside/secret.wav", "out.wav")
	link(root+"/drive/Kits", "in")
	link(root+"/drive/real.wav", "in.wav")
	link(root+"/nowhere", "broken.wav")
	fixed := []browsePlace{{"Internal", root + "/drive"}}

	f := listFolder(Browse{ID: 1, Path: root + "/drive"}, fixed, root+"/none")
	if names(f) != "in/ Kits/ in.wav real.wav" {
		t.Errorf("links that stay inside are listed, links that lead out are not: %s", names(f))
	}
	if got := listFolder(Browse{ID: 2, Path: root + "/drive/out"}, fixed, root+"/none"); !got.top {
		t.Errorf("a link out of the place is not followed: %+v", got)
	}
	in := listFolder(Browse{ID: 3, Path: root + "/drive/in"}, fixed, root+"/none")
	if in.path != root+"/drive/Kits" || names(in) != "kick.wav" {
		t.Errorf("a link inside the place is the folder it leads to: %+v", in)
	}
}

func TestListFolderMost(t *testing.T) {
	var files []string
	for i := 0; i < browseMost+20; i++ {
		files = append(files, filepath.Join("d", "s"+strings.Repeat("0", 4-len(itoa(i)))+itoa(i)+".wav"))
	}
	root := tree(t, files...)
	f := listFolder(Browse{ID: 1, Path: root + "/d"}, []browsePlace{{"Internal", root}}, root+"/none")
	if len(f.entries) != browseMost || !f.more || f.entries[0].name != "s0000.wav" {
		t.Errorf("%d entries, more %v, first %q", len(f.entries), f.more, f.entries[0].name)
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b []byte
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

func TestFolderLua(t *testing.T) {
	got := string(folderLua(folder{id: 12, path: "/media/Drive/My \"Kits\"", name: "My \"Kits\"", parent: "/media/Drive", more: true,
		entries: []browseEntry{{name: "Old", dir: true}, {name: "Kick\n.wav"}}}))
	want := "-- A folder of the MPC's, listed by the Push 2's display helper for the Push 2 script.\n" +
		`return { id = 12, path = "/media/Drive/My \"Kits\"", name = "My \"Kits\"", parent = "/media/Drive", more = true,` + "\n" +
		"  entries = {\n" +
		`    { name = "Old", dir = true },` + "\n" +
		`    { name = "Kick\010.wav" },` + "\n" +
		"  } }\n"
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	top := string(folderLua(folder{id: 1, name: "Places", top: true, entries: []browseEntry{{name: "Internal", dir: true, path: "/nvme"}}}))
	if !strings.Contains(top, `return { id = 1, path = "", name = "Places",`+"\n") || strings.Contains(top, "parent") ||
		!strings.Contains(top, `{ name = "Internal", dir = true, path = "/nvme" },`) {
		t.Errorf("the places have nothing above them, and each its path:\n%s", top)
	}
	failed := string(folderLua(folder{id: 2, path: "/nvme/x", name: "x", parent: "/nvme", failed: "This folder can't be read"}))
	if !strings.Contains(failed, `parent = "/nvme", failed = "This folder can't be read",`) {
		t.Errorf("a folder that can't be read says so:\n%s", failed)
	}
}

func TestBrowserAsksOnce(t *testing.T) {
	b := &browser{asked: make(chan Browse, 1)}
	ask := func(id int64, path string) *State {
		return &State{Version: 1, Alive: true, Browse: &Browse{ID: id, Path: path}}
	}
	b.set(ask(1, "/a"))
	b.set(ask(1, "/a")) // the same state again: the same question
	if got := <-b.asked; got != (Browse{1, "/a"}) {
		t.Errorf("asked %+v", got)
	}
	select {
	case got := <-b.asked:
		t.Errorf("asked again: %+v", got)
	default:
	}
	b.set(ask(2, "/b"))
	b.set(ask(3, "/c")) // before the one before was taken: only the newest waits
	if got := <-b.asked; got != (Browse{3, "/c"}) {
		t.Errorf("the newest question waits, got %+v", got)
	}
	b.set(&State{Version: 1, Alive: true})
	b.set(&State{Version: 1, Browse: &Browse{ID: 9, Path: "/z"}}) // not alive
	b.set(nil)
	select {
	case got := <-b.asked:
		t.Errorf("nothing was asked, got %+v", got)
	default:
	}
}

func TestStateBrowse(t *testing.T) {
	s, err := parseState([]byte(`{"v":1,"alive":true,"browse":{"id":4000000000,"path":"/media/Drive/Kits"}}`))
	if err != nil || s.Browse == nil || s.Browse.ID != 4000000000 || s.Browse.Path != "/media/Drive/Kits" {
		t.Errorf("state %+v, %v", s, err)
	}
}
