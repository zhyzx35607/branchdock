package git

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// BranchActivity describes the most recent commit on a local branch.
type BranchActivity struct {
	Branch            string `json:"branch"`
	LastCommit        string `json:"last_commit"`
	LastCommitTime    string `json:"last_commit_time"`
	LastCommitMessage string `json:"last_commit_message"`
}

// ListBranchActivity lists local branches ordered by their most recent commit
// time, newest first.
func ListBranchActivity(repoPath string) ([]BranchActivity, error) {
	if strings.TrimSpace(repoPath) == "" {
		return nil, errors.New("repository path must not be empty")
	}
	if _, err := run(repoPath, "rev-parse", "--git-dir"); err != nil {
		return nil, fmt.Errorf("open Git repository: %w", err)
	}

	branches, err := listBranchRefs(repoPath)
	if err != nil {
		return nil, err
	}
	if len(branches) == 0 {
		return nil, errors.New("list local branches: repository has no local branches")
	}

	type activityWithTime struct {
		activity BranchActivity
		when     time.Time
	}
	activities := make([]activityWithTime, 0, len(branches))
	for _, branch := range branches {
		when, err := time.Parse(time.RFC3339, branch.commitTime)
		if err != nil {
			return nil, fmt.Errorf("parse commit time for branch %q: %w", branch.name, err)
		}
		activities = append(activities, activityWithTime{
			activity: BranchActivity{
				Branch:            branch.name,
				LastCommit:        branch.oid,
				LastCommitTime:    branch.commitTime,
				LastCommitMessage: branch.subject,
			},
			when: when,
		})
	}
	sort.Slice(activities, func(i, j int) bool {
		if activities[i].when.Equal(activities[j].when) {
			return activities[i].activity.Branch < activities[j].activity.Branch
		}
		return activities[i].when.After(activities[j].when)
	})

	result := make([]BranchActivity, len(activities))
	for index, activity := range activities {
		result[index] = activity.activity
	}
	return result, nil
}
