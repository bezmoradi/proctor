package protdiff

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"proctor/internal/expr"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/strictyaml"
)

func redactionAdded(b, h *model.Config) []Weakening {
	var out []Weakening
	var bp, hp []string
	if b.Redaction != nil {
		bp = b.Redaction.JSONPaths
	}
	if h.Redaction != nil {
		hp = h.Redaction.JSONPaths
	}
	basePaths := make([]string, 0, len(bp))
	for _, jp := range bp {
		if c, ok := expr.CanonicalPattern(jp); ok {
			jp = c
		}
		basePaths = append(basePaths, jp)
	}
	for _, jp := range hp {
		c, ok := expr.CanonicalPattern(jp)
		if !ok {
			c = jp
		}
		if !redactionCovered(c, basePaths) {
			out = append(out, Weakening{Kind: "redaction_added",
				Detail: fmt.Sprintf("redaction.json_paths entry %s was added: that value now reads [redacted] in the report, transcripts and approved logs, so a transcript or approved log that compared it no longer does, and a change to it passes unseen", jp)})
		}
	}
	baseHeaders := b.Redaction.HeaderNames()
	if h.Redaction != nil {
		for _, name := range h.Redaction.Headers {
			if !baseHeaders[strings.ToLower(name)] {
				out = append(out, Weakening{Kind: "redaction_added",
					Detail: fmt.Sprintf("redaction.headers entry %s was added: that header's value now reads [redacted] to assertions, saves, transcripts and approved logs, so a claim on it may pass without seeing it", name)})
			}
		}
	}
	return out
}

func rawConfigList(repo Source, tree map[string]gitrepo.Entry, configPath, key string) (list []string, parsed, decoded bool) {
	e, ok := tree[configPath]
	if !ok || !e.Regular() {
		return nil, false, false
	}
	data, err := repo.Blob(e.OID)
	if err != nil {
		return nil, false, false
	}
	doc, err := strictyaml.Parse(data)
	if err != nil {
		return nil, false, false
	}
	n := mappingValue(doc, key)
	if n == nil {
		return nil, true, true
	}
	if n.Decode(&list) != nil {
		return nil, true, false
	}
	return list, true, true
}

func protectionNarrowed(repo Source, configPath string, was, now []string, bt, ht map[string]gitrepo.Entry) []Weakening {
	root := path.Dir(configPath)
	var out []Weakening
	bo, bParsed, bOK := rawConfigList(repo, bt, configPath, "protected_owners")
	ho, hParsed, hOK := rawConfigList(repo, ht, configPath, "protected_owners")
	if !bParsed || !hParsed {
		return nil
	}
	lost := map[string][]string{}
	for _, p := range union(bt, ht) {
		if integrity.Protected(p, root, was) && !integrity.Protected(p, root, now) {
			for _, e := range was {
				if p == e || strings.HasSuffix(e, "/") && strings.HasPrefix(p, e) {
					lost[e] = append(lost[e], p)
					break
				}
			}
		}
	}
	for _, e := range was {
		files := lost[e]
		covered := slices.Contains(now, e)
		for _, n := range now {
			if strings.HasSuffix(n, "/") && strings.HasPrefix(e, n) {
				covered = true
			}
		}
		if covered || len(files) == 0 && integrity.Protected(e, root, nil) {
			continue
		}
		detail := fmt.Sprintf("protected_paths entry %s was removed or narrowed", e)
		if len(files) == 0 {
			detail += "; it protected no file at base, but a file added under it later would have needed approval"
		} else if len(files) == 1 {
			detail += "; 1 file it protected at base no longer is, so a later change to it needs no approval and proctor diff won't list it"
		} else {
			detail += fmt.Sprintf("; %d files it protected at base no longer are, so a later change to them needs no approval and proctor diff won't list it", len(files))
		}
		out = append(out, Weakening{Kind: "protection_narrowed", Detail: detail, Changes: files})
	}
	if bOK != hOK || !slices.Equal(slices.Sorted(slices.Values(bo)), slices.Sorted(slices.Values(ho))) {
		out = append(out, Weakening{Kind: "protection_narrowed",
			Detail: fmt.Sprintf("protected_owners %s became %s: who must own the protected files in CODEOWNERS, and so who approves a change to them, changed", ownersText(bo, bOK), ownersText(ho, hOK))})
	}
	return out
}

func ownersText(owners []string, decoded bool) string {
	switch {
	case !decoded:
		return "(not a list of names)"
	case owners == nil:
		return "(none)"
	}
	return "[" + strings.Join(owners, ", ") + "]"
}
