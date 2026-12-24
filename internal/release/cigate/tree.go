package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// A tree is tested once: the pull request's run tested the merge of its head
// into main, and when that is the very tree of the commit main now holds, the
// commit needs no run of its own. sameTree decides it from GitHub's own
// answers, never from a name a run could write itself:
//
//   - the commit is the merge commit of one pull request of this repository,
//     and no other pull request has that head (its run would be of another
//     merge);
//   - the head's tree is the commit's tree;
//   - the head holds the commit's parent, the main it was merged into. main
//     only moves forward, so the head holds every main its runs merged it
//     into, and each of those merges is the head's own tree.
//
// The workflow file is part of the tree, so the run that is trusted is the run
// of the workflow main holds.

type gitCommit struct {
	SHA    string `json:"sha"`
	Commit struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	} `json:"commit"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

type pull struct {
	MergedAt       *string `json:"merged_at"`
	MergeCommitSHA string  `json:"merge_commit_sha"`
	Head           struct {
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"`
	} `json:"head"`
}

type comparison struct {
	MergeBase struct {
		SHA string `json:"sha"`
	} `json:"merge_base_commit"`
	BehindBy *int `json:"behind_by"`
}

// The files of a proof directory, each GitHub's answer as ci-gate.sh saved it.
const (
	commitFile    = "commit.json"     // repos/R/commits/SHA
	pullsFile     = "pulls.json"      // repos/R/commits/SHA/pulls
	headFile      = "head.json"       // repos/R/commits/HEAD
	headPullsFile = "head-pulls.json" // repos/R/commits/HEAD/pulls
	compareFile   = "compare.json"    // repos/R/compare/PARENT...HEAD
)

func readJSON(dir, name string, v any) error {
	data, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- a path the caller names
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s is not GitHub's answer: %w", name, err)
	}
	return nil
}

// parentAndHead are the two commits a proof compares, from its first two
// answers: the one parent of sha, and the head of the pull request of repo that
// sha merged.
func parentAndHead(dir, sha, repo string) (parent, head string, err error) {
	var c gitCommit
	var pulls []pull
	if err := errors.Join(readJSON(dir, commitFile, &c), readJSON(dir, pullsFile, &pulls)); err != nil {
		return "", "", err
	}
	if c.SHA != sha || len(c.Parents) != 1 {
		return "", "", fmt.Errorf("the commit has %d parents, not the one of a squashed pull request", len(c.Parents))
	}
	i := slices.IndexFunc(pulls, func(p pull) bool {
		return p.MergedAt != nil && p.MergeCommitSHA == sha && p.Head.Repo != nil && p.Head.Repo.FullName == repo && fullSHA.MatchString(p.Head.SHA)
	})
	if i < 0 {
		return "", "", errors.New("it is the merge commit of no pull request of this repository")
	}
	return c.Parents[0].SHA, pulls[i].Head.SHA, nil
}

// sameTree returns the head whose pull-request run tested the tree of sha.
func sameTree(dir, sha, repo string) (string, error) {
	parent, head, err := parentAndHead(dir, sha, repo)
	if err != nil {
		return "", err
	}
	var c, h gitCommit
	var of []pull
	var d comparison
	if err := errors.Join(readJSON(dir, commitFile, &c), readJSON(dir, headFile, &h), readJSON(dir, headPullsFile, &of), readJSON(dir, compareFile, &d)); err != nil {
		return "", err
	}
	if h.SHA != head || !fullSHA.MatchString(h.Commit.Tree.SHA) || h.Commit.Tree.SHA != c.Commit.Tree.SHA {
		return "", fmt.Errorf("its tree is not the tree of the pull request's head %s", head[:12])
	}
	if d.BehindBy == nil || *d.BehindBy != 0 || d.MergeBase.SHA != parent {
		return "", fmt.Errorf("the pull request's head %s does not hold the main it was merged into", head[:12])
	}
	n := 0
	for _, p := range of {
		if p.Head.SHA == head {
			n++
		}
	}
	if n != 1 {
		return "", fmt.Errorf("%d pull requests have the head %s: a run of it may be of another merge", n, head[:12])
	}
	return head, nil
}
