package orchestrator

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const approvalSummary = "Codex requested operator approval; phase stopped without approval or retry. Inspect this task's phase log, remove the unnecessary privileged operation or provide a permitted local alternative, then explicitly resume."

// Match only the pinned Symphony runtime's task-specific failure/block messages,
// not arbitrary task text containing approval_required.
func approvalRequired(data []byte, id string) bool {
	failure := []byte("Agent run failed for issue_id=" + id + " issue_identifier=" + id + ": {:approval_required,")
	blocked := []byte("Agent task blocked for issue_id=" + id + " issue_identifier=" + id + " session_id=")
	exited := []byte("Agent task exited for issue_id=" + id + " session_id=")
	retry := []byte("Retrying issue_id=" + id + " issue_identifier=" + id + " ")
	for _, line := range bytes.Split(data, []byte("\n")) {
		if bytes.Contains(line, failure) ||
			(bytes.Contains(line, blocked) && bytes.Contains(line, []byte("codex turn requires approval"))) ||
			((bytes.Contains(line, exited) || bytes.Contains(line, retry)) && bytes.Contains(line, []byte("{:approval_required,"))) {
			return true
		}
	}
	return false
}

func phaseApprovalRequired(logRoot, id string) bool {
	files, _ := filepath.Glob(filepath.Join(logRoot, "log", "symphony.log.*"))
	for _, p := range files {
		suffix := strings.TrimPrefix(filepath.Base(p), "symphony.log.")
		if _, e := strconv.Atoi(suffix); e != nil {
			continue
		} // skip disk-log indices
		f, e := os.Open(p)
		if e != nil {
			continue
		}
		st, e := f.Stat()
		if e != nil || !st.Mode().IsRegular() {
			f.Close()
			continue
		}
		// Bounded reads of the current phase's own rolling logs only.
		start := max(int64(0), st.Size()-(256<<10))
		_, e = f.Seek(start, io.SeekStart)
		if e == nil {
			tail, _ := io.ReadAll(io.LimitReader(f, 256<<10))
			if approvalRequired(tail, id) {
				f.Close()
				return true
			}
		}
		f.Close()
	}
	return false
}
