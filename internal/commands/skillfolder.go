package commands

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"proctor/agent-plugin"
)

const (
	skillFile          = "SKILL.md"
	skillRecordFile    = ".proctor-skill.json"
	skillOriginHeading = "\n## The skill of your release\n"
)

var linkUp = regexp.MustCompile(`\]\((\.\./[^)#]+)`)

type skillRecord struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

type skillFolder struct {
	exists  bool
	record  skillRecord
	refusal string
	changes []string
}

func (s skillFolder) holds(files []newFile) bool {
	return s.record.Version == Version && maps.Equal(s.record.Files, sumsOf(files))
}

func builtInSkill(again string) ([]newFile, error) {
	var files []newFile
	err := fs.WalkDir(agentplugin.Files, agentplugin.SkillFolder, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := agentplugin.Files.ReadFile(p)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(p, agentplugin.SkillFolder+"/")
		text := string(data)
		if name == skillFile {
			if text, err = withSkillOrigin(text, again); err != nil {
				return err
			}
		}
		files = append(files, newFile{path: name, data: withDocsAddresses(p, text)})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("the skill built into this proctor: %w", err)
	}
	record, err := json.MarshalIndent(skillRecord{Version: Version, Files: sumsOf(files)}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(files, newFile{path: skillRecordFile, data: string(record) + "\n"}), nil
}

func sumsOf(files []newFile) map[string]string {
	sums := map[string]string{}
	for _, f := range files {
		if f.path != skillRecordFile {
			sums[f.path] = sumOf([]byte(f.data))
		}
	}
	return sums
}

func sumOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func withSkillOrigin(text, again string) (string, error) {
	before, section, found := strings.Cut(text, skillOriginHeading)
	_, after, ends := strings.Cut(section, "\n## ")
	if !found || !ends {
		return "", fmt.Errorf("%s has no section %q followed by another", skillFile, strings.TrimSpace(skillOriginHeading))
	}
	links := "The links to Proctor's docs lead to that release's pages on GitHub."
	if docsRef() == docsBranch {
		links = "That is a development build, which has no release tag, so the links to Proctor's docs lead to its `" + docsBranch + "` branch, which can differ from this build: where they disagree with this text or with what `proctor` accepts, this text and that `proctor` win."
	}
	return before + skillOriginHeading + "\nThis is the skill of Proctor " + Version + ", written by `" + again + "`. Before anything else, run `proctor version`. When it prints another version, tell the user that this skill doesn't match their Proctor and that `" + again + "` writes the one that does; until they have run it, trust that `proctor`, its `--help` and its own release's docs over this text where they disagree.\n\n" + links + "\n\n## " + after, nil
}

func withDocsAddresses(file, text string) string {
	return linkUp.ReplaceAllStringFunc(text, func(link string) string {
		target := path.Join(path.Dir(file), strings.TrimPrefix(link, "]("))
		if strings.HasPrefix(target, agentplugin.SkillFolder+"/") {
			return link
		}
		return "](" + docsAddress(path.Join(agentplugin.Folder, target))
	})
}

func readSkillFolder(dir string) (skillFolder, error) {
	fi, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return skillFolder{}, nil
	case err != nil:
		return skillFolder{}, err
	case fi.Mode()&fs.ModeSymlink != 0:
		return skillFolder{refusal: dir + " is a symbolic link, and Proctor never writes through one, even with --replace; remove the link first"}, nil
	case !fi.IsDir():
		return skillFolder{refusal: fmt.Sprintf("%s is %s, not a folder; move it away first", dir, notFolder(fi.Mode()))}, nil
	}
	found := map[string]fs.FileMode{}
	var links []string
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if d.Type()&fs.ModeSymlink != 0 {
			links = append(links, p)
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		found[filepath.ToSlash(rel)] = d.Type()
		return nil
	})
	if err != nil {
		return skillFolder{}, err
	}
	if len(links) > 0 {
		return skillFolder{refusal: strings.Join(links, ", ") + ": a symbolic link in the skill's folder, which Proctor never replaces, even with --replace; remove it first"}, nil
	}
	s := skillFolder{exists: true}
	if mode, ok := found[skillRecordFile]; ok {
		if s.record, err = readSkillRecord(filepath.Join(dir, skillRecordFile), mode); err != nil {
			return skillFolder{}, err
		}
		if s.record.Version == "" {
			s.changes = append(s.changes, skillRecordFile+" (not a record Proctor wrote)")
		}
		delete(found, skillRecordFile)
	}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		sum, recorded := s.record.Files[name]
		if !recorded {
			s.changes = append(s.changes, name+" (not written by Proctor)")
			continue
		}
		same := false
		if found[name].IsRegular() {
			data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
			if err != nil {
				return skillFolder{}, err
			}
			same = sumOf(data) == sum
		}
		if !same {
			s.changes = append(s.changes, name+" (edited)")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.record.Files)) {
		if _, ok := found[name]; !ok {
			s.changes = append(s.changes, name+" (removed)")
		}
	}
	return s, nil
}

func readSkillRecord(file string, mode fs.FileMode) (skillRecord, error) {
	if !mode.IsRegular() {
		return skillRecord{}, nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return skillRecord{}, err
	}
	var r skillRecord
	if json.Unmarshal(data, &r) != nil || len(r.Files) == 0 {
		return skillRecord{}, nil
	}
	return r, nil
}
