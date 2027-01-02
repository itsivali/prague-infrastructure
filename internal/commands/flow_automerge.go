package commands

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// maxMRTitle is GitLab's title limit (255) with room to spare.
const maxMRTitle = 250

// mrTitle is s cut to GitLab's title limit on a rune boundary, with an
// ellipsis when cut; the full text still goes in the description.
func mrTitle(s string) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) <= maxMRTitle {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:maxMRTitle-1])) + "…"
}

// flowMRIID is the IID of the open MR from branch, or "".
func flowMRIID(repoDir, branch string) string {
	out, err := gitRun(repoDir, "glab", "mr", "list", "--source-branch", branch, "--output", "json")
	if err != nil {
		return ""
	}
	var mrs []struct {
		IID int `json:"iid"`
	}
	if json.Unmarshal([]byte(out), &mrs) != nil || len(mrs) == 0 {
		return ""
	}
	return strconv.Itoa(mrs[0].IID)
}

// autoMergePoll is how often flowAutoMerge looks for the MR's pipeline.
var autoMergePoll = 5 * time.Second

// flowAutoMerge sets GitLab's auto-merge on MR iid: it merges itself when its
// pipeline passes, removing the source branch. It first waits (up to wait)
// for the pipeline to exist, because auto-merge on an MR with no pipeline
// yet can merge it at once, before CI has run. A failed pipeline is
// refused: fix it, push, and set auto-merge again.
func flowAutoMerge(f *flowCtx, iid string, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		status, found, err := flowMRPipelineStatus(f, iid)
		switch {
		case err == nil && found && (status == "failed" || status == "canceled"):
			return fmt.Errorf("the pipeline %s; not setting auto-merge", status)
		case err == nil && found:
			// The merge API itself: `glab mr merge --auto-merge` got 405 while
			// the pipeline was still pending. GitLab also answers 405 while it
			// is still checking a new MR's mergeability: retry until wait.
			out, err := gitRun(f.repoDir, "glab", "api", "-X", "PUT", "projects/:id/merge_requests/"+iid+"/merge",
				"-f", "merge_when_pipeline_succeeds=true", "-f", "should_remove_source_branch=true")
			if err == nil {
				return nil
			}
			if !strings.Contains(out, "405") || time.Now().After(deadline) {
				return fmt.Errorf("set auto-merge: %s", tail(strings.TrimSpace(out), 2))
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no pipeline for !%s after %s; set auto-merge later with `ivali flow merge`", iid, wait)
		}
		time.Sleep(autoMergePoll)
	}
}
