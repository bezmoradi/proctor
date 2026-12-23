package protdiff

func additions(ws []Weakening) []Weakening {
	for i := range ws {
		ws[i].addition = true
	}
	return ws
}

func (r *Result) splitAdditions() {
	var kept []Weakening
	for _, w := range r.Weakenings {
		if w.addition {
			r.Additions = append(r.Additions, w)
			continue
		}
		kept = append(kept, w)
	}
	r.Weakenings = kept
}
