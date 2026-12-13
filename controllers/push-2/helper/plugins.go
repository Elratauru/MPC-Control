package main

// The MPC's instruments, for the Push 2 script's own list of plugins. The MPC gives a
// controller script no list of its plugins, and a script can't look at the MPC's disk. This
// program can: each of the MPC's plugins is a folder there,
//
//	<root>/<maker> - MPC - <name>/Presets/000-<preset>.xpl
//
// and each preset file names its plugin in its first lines:
//
//	<PLUGIN name="Hype" format="MPC" category="Synth" manufacturer="AIR Music Technology"
//	        ... isInstrument="1" .../>
//
// So the instruments are listed from those folders, each with its first preset file, and the
// list is left where the script can read it (pluginsFile, as Lua). The script hands the chosen
// plugin's file to the MPC (mpc.project.Load), which puts that plugin on the current track.
// The folders are only read. Seen on the MPC Live III, MPC OS 3.10.1, 2026-12-11.

import (
	"bytes"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	pluginsFile  = "/tmp/push2-plugins.lua"
	pluginsEvery = 2 * time.Minute // how often the folders are looked at again
	presetHead   = 4096            // the plugin is named well within this much of a preset file
)

// pluginRoots are the folders that hold a folder for each plugin: the ones that come with the
// MPC's software, the ones on its own drive, and any on a drive that is plugged in.
var pluginRoots = []string{"/usr/share/Akai/Content/Synths", "/synths/Synths", "/media/*/Synths"}

type instrument struct{ name, maker, path string }

var (
	pluginTag  = regexp.MustCompile(`(?s)<PLUGIN\s[^>]*>`)
	pluginAttr = regexp.MustCompile(`(\w+)="([^"]*)"`)
)

// presetPlugin reads the plugin a preset file is for from the start of the file. An instrument
// is what the file calls one and that takes no audio in: the MPC's AIR Pitch Shifter, an
// effect, is called an instrument in its preset files (seen 2026-12-11), with two inputs.
func presetPlugin(head []byte) (name, maker string, isInstrument, ok bool) {
	tag := pluginTag.Find(head)
	if tag == nil {
		return "", "", false, false
	}
	called, inputs := false, "0"
	for _, m := range pluginAttr.FindAllSubmatch(tag, -1) {
		value := html.UnescapeString(string(m[2]))
		switch string(m[1]) {
		case "name":
			name = value
		case "manufacturer":
			maker = value
		case "isInstrument":
			called = value == "1"
		case "numInputs":
			inputs = value
		}
	}
	return name, maker, called && inputs == "0", name != ""
}

// forPluginTrack says whether an instrument is one for a plugin track. The parts of the MPC's
// drum synth ("DrumSynth:Kick"...) are instruments too, but they belong to drum tracks: the
// MPC's own list of plugins for a plugin track leaves them out.
func forPluginTrack(name string) bool { return !strings.HasPrefix(name, "DrumSynth") }

// firstPreset is the first preset file of a plugin's folder, by name, as the MPC orders them.
func firstPreset(folder string) string {
	entries, err := os.ReadDir(filepath.Join(folder, "Presets")) // sorted by name
	if err != nil {
		return ""
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(filepath.Ext(e.Name()), ".xpl") {
			return filepath.Join(folder, "Presets", e.Name())
		}
	}
	return ""
}

func readHead(path string, n int) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	buf := make([]byte, n)
	got, _ := f.Read(buf)
	return buf[:got]
}

// findInstruments lists the instruments under the roots (patterns, as filepath.Glob takes
// them), by name. A plugin found twice is listed once, from the root named first.
func findInstruments(roots []string) []instrument {
	var found []instrument
	seen := map[string]bool{}
	for _, pattern := range roots {
		dirs, _ := filepath.Glob(pattern)
		sort.Strings(dirs)
		for _, root := range dirs {
			folders, err := os.ReadDir(root)
			if err != nil {
				continue
			}
			for _, folder := range folders {
				preset := firstPreset(filepath.Join(root, folder.Name()))
				if preset == "" {
					continue
				}
				name, maker, isInstrument, ok := presetPlugin(readHead(preset, presetHead))
				if !ok || !isInstrument || !forPluginTrack(name) || seen[name] {
					continue
				}
				seen[name] = true
				found = append(found, instrument{name, maker, preset})
			}
		}
	}
	sort.SliceStable(found, func(i, j int) bool {
		a, b := strings.ToLower(found[i].name), strings.ToLower(found[j].name)
		return a < b || (a == b && found[i].name < found[j].name)
	})
	return found
}

// luaString writes s as a Lua string. Lua reads what is between the quotes as bytes, so only
// the quote, the backslash and what is not printable need writing another way.
func luaString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c == 0x7f:
			fmt.Fprintf(&b, "\\%03d", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// pluginsLua is the list as the script reads it: Lua that returns a table.
func pluginsLua(list []instrument) []byte {
	var b bytes.Buffer
	b.WriteString("-- The MPC's instruments, listed by the Push 2's display helper for the Push 2 script.\nreturn {\n")
	for _, p := range list {
		fmt.Fprintf(&b, "  { name = %s, maker = %s, path = %s },\n", luaString(p.name), luaString(p.maker), luaString(p.path))
	}
	b.WriteString("}\n")
	return b.Bytes()
}

// keepPlugins writes the list, and again whenever the folders have something else in them
// (a plugin installed, a drive plugged in), until stop is closed.
func keepPlugins(stop <-chan struct{}) {
	var written []byte
	for {
		list := findInstruments(pluginRoots)
		if text := pluginsLua(list); !bytes.Equal(text, written) {
			err := os.WriteFile(pluginsFile+".new", text, 0o644)
			if err == nil {
				err = os.Rename(pluginsFile+".new", pluginsFile)
			}
			if err != nil {
				fmt.Println("plugins: the list could not be written:", err)
			} else {
				written = text
				fmt.Printf("plugins: %d instruments listed in %s\n", len(list), pluginsFile)
			}
		}
		select {
		case <-stop:
			return
		case <-time.After(pluginsEvery):
		}
	}
}

// printPlugins is "push2-helper plugins": the list as the script would be given it, to check
// on an MPC what is found.
func printPlugins() error {
	_, err := os.Stdout.Write(pluginsLua(findInstruments(pluginRoots)))
	return err
}
