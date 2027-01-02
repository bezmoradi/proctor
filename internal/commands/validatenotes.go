package commands

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/bezmoradi/proctor/protocol/clipolicy"
	"github.com/bezmoradi/proctor/protocol/plural"
	"proctor/internal/expr"
	"proctor/internal/gitrepo"
	"proctor/internal/integrity"
	"proctor/internal/model"
	"proctor/internal/protdiff"
)

const notedSteps = 5

var hostOnlyFields = []string{"signal", "cpu_user_ms", "cpu_system_ms", "max_rss_kib"}

func validateNotes(r *integrity.Report, steps map[model.StepRef]model.StepInfo, repo *gitrepo.Repo, inGit bool, commit string) ([]string, error) {
	notes := []string{fixedWaitNote(r, steps), waitAfterNote(r, steps), hostFieldsNote(r), commandsNote(r), proofsNote(r, commit), proofsAloneNote(r)}
	if inGit {
		owners, err := ownerNote(r, repo, commit)
		if err != nil {
			return nil, err
		}
		notes = append(notes, owners)
	}
	return slices.DeleteFunc(notes, func(n string) bool { return n == "" }), nil
}

func fixedWaitNote(r *integrity.Report, steps map[model.StepRef]model.StepInfo) string {
	var found []string
	eachStep(r, func(ref model.StepRef, name string, st *model.Step) {
		if st.Wait != "" && steps[ref].Kind == "observe" && st.Eventually == nil && st.Consistently == nil && st.Never == nil {
			found = append(found, name+" ("+st.Wait+")")
		}
	})
	if len(found) == 0 {
		return ""
	}
	return fmt.Sprintf("%s for a fixed time and then %s once: %s. On a slower machine that look can come too early: use eventually when the step waits for something to happen, and keep wait only when the time itself is what the application measures.",
		plural.Count(len(found), "step")+" "+plural.Word(len(found), "waits", "wait"), plural.Word(len(found), "looks", "look"), shortList(found, notedSteps))
}

func waitAfterNote(r *integrity.Report, steps map[model.StepRef]model.StepInfo) string {
	var found []string
	var before model.StepRef
	var earlier *model.Step
	eachStep(r, func(ref model.StepRef, name string, st *model.Step) {
		next := before
		next.Index++
		if st.Wait != "" && steps[ref].Kind == "act" && next == ref && earlier.Eventually != nil {
			found = append(found, name+" ("+st.Wait+")")
		}
		before, earlier = ref, st
	})
	if len(found) == 0 {
		return ""
	}
	return fmt.Sprintf("%s a fixed time after a step that waited with eventually: %s. When something else has to happen in between, a slower machine can need longer: look for it with that eventually, and keep wait only when the time itself matters, such as for a program that drops a key pressed too early and shows nothing when it is ready.",
		plural.Count(len(found), "step")+" "+plural.Word(len(found), "acts", "act"), shortList(found, notedSteps))
}

func hostFieldsNote(r *integrity.Report) string {
	var found []string
	eachStep(r, func(_ model.StepRef, name string, st *model.Step) {
		driver, _, ok := model.SplitDo(st.Do)
		if !ok || r.Config.Drivers[driver].Official != "cli" {
			return
		}
		var read []string
		for _, p := range integrity.StepPaths(st) {
			path, err := expr.ParsePath(p)
			if err != nil || len(path.Segments()) == 0 {
				continue
			}
			if field := path.Segments()[0].Name; slices.Contains(hostOnlyFields, field) && !slices.Contains(read, field) {
				read = append(read, field)
			}
		}
		if len(read) > 0 {
			slices.Sort(read)
			found = append(found, name+" ("+strings.Join(read, ", ")+")")
		}
	})
	if len(found) == 0 {
		return ""
	}
	return fmt.Sprintf("%s what a cli driver gives only on the machine Proctor runs on, never in a container: %s. Where the binding runs the commands in a container, such as in a pipeline, the fields are missing, so such a claim fails, or passes without showing anything when it is absent.",
		plural.Count(len(found), "step")+" "+plural.Word(len(found), "reads", "read"), shortList(found, notedSteps))
}

func commandsNote(r *integrity.Report) string {
	var near []string
	for _, name := range slices.Sorted(maps.Keys(r.Config.Drivers)) {
		d := r.Config.Drivers[name]
		policy, _ := d.Policy.(map[string]any)
		commands, _ := policy[clipolicy.CommandsKey].(map[string]any)
		if d.Official == "cli" && len(commands)*10 >= clipolicy.MaxCommands*9 {
			near = append(near, fmt.Sprintf("driver %s declares %d of the %d commands a cli driver may declare", name, len(commands), clipolicy.MaxCommands))
		}
	}
	if len(near) == 0 {
		return ""
	}
	return strings.Join(near, "; ") + ". When more are to come, move some that belong together to a second driver with official: cli."
}

func proofsNote(r *integrity.Report, commit string) string {
	if commit == "" || len(r.Manifest.Proofs) == 0 {
		return ""
	}
	return fmt.Sprintf("%s/%s lists %s under proofs, so an authoritative run refuses this commit, since only proctor prove, in local mode, settles proofs (PRF-05). If an authoritative run is to read this manifest, list the proofs in the manifest of a project that none reads.",
		r.ProtectedRoot, r.Config.Manifest, plural.Count(len(r.Manifest.Proofs), "proof file"))
}

func proofsAloneNote(r *integrity.Report) string {
	if len(r.Manifest.Specifications) > 0 {
		return ""
	}
	return fmt.Sprintf("the manifest %s/%s lists proofs and no specifications: proctor prove settles them, and proctor run and proctor discover refuse such a manifest (INT-04).", r.ProtectedRoot, r.Config.Manifest)
}

func ownerNote(r *integrity.Report, repo *gitrepo.Repo, commit string) (string, error) {
	src := protdiff.Source(repo)
	if commit == "" {
		src, commit = protdiff.NewWorktree(repo, r.ConfigPath), protdiff.WorkingTree
	}
	tree, err := src.Tree(commit)
	if err != nil {
		return "", fmt.Errorf("listing the files CODEOWNERS covers: %v", err)
	}
	codeowners, file, err := codeownersAt(src, tree)
	if err != nil || file == "" {
		return "", err
	}
	paths := slices.Collect(maps.Keys(tree))
	protected := slices.DeleteFunc(paths, func(p string) bool { return !integrity.Protected(p, r.ProtectedRoot, r.Config.ProtectedPaths) })
	slices.Sort(protected)
	ownerless := codeowners.Ownerless(protected)
	if len(ownerless) == 0 {
		return "", nil
	}
	return fmt.Sprintf("no rule in %s gives an owner to %s: %s. An authoritative run refuses a change to such a file until the base branch has a rule for it (INT-25).",
		file, plural.Count(len(ownerless), "protected file"), shortList(ownerless, notedSteps)), nil
}

func eachStep(r *integrity.Report, visit func(ref model.StepRef, name string, st *model.Step)) {
	seen := map[string]bool{}
	for _, sf := range r.Specs {
		for i := range sf.Spec.Scenarios {
			sc := &sf.Spec.Scenarios[i]
			id := sc.ID
			if sc.Case != nil {
				id = sc.Case.Table
			}
			for _, phase := range []struct {
				name  string
				steps []model.Step
			}{{"setup", sc.Setup}, {"steps", sc.Steps}, {"cleanup", sc.Cleanup}, {"teardown", sc.Teardown}} {
				for j := range phase.steps {
					name := id + " " + phase.steps[j].ID
					if key := sf.Path + "\x00" + phase.name + "\x00" + name; !seen[key] {
						seen[key] = true
						visit(model.StepRef{Spec: sf.Path, Scenario: sc.ID, Phase: phase.name, Index: j}, name, &phase.steps[j])
					}
				}
			}
		}
	}
}
