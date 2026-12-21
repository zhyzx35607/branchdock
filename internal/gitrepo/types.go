package gitrepo

// Worktree describes one Git worktree associated with the repository.
type Worktree struct {
	Path     string `json:"path"`
	Branch   string `json:"branch"`
	Head     string `json:"head"`
	Target   string `json:"target"`
	Detached bool   `json:"detached"`
	IsMain   bool   `json:"is_main"`
	Changes  int    `json:"changes"`
	Dirty    bool   `json:"dirty"`
	Main     bool   `json:"main"`
	Current  bool   `json:"current"`
	Ahead    int    `json:"ahead"`
	Behind   int    `json:"behind"`

	// BaseRef is the local branch used by ListWorktreesAgainstBase.  The
	// comparison fields below are populated by that method and are left empty
	// by the existing worktree overview methods.
	BaseRef          string       `json:"base_ref,omitempty"`
	AheadCommits     []Commit     `json:"ahead_commits,omitempty"`
	UncommittedFiles []FileChange `json:"uncommitted_files,omitempty"`

	SummaryStatus  string `json:"summary_status"`
	SummaryMessage string `json:"summary_message"`
	ChangedFiles   int    `json:"changed_files"`
	Insertions     int    `json:"insertions"`
	Deletions      int    `json:"deletions"`
}

// FileChange describes a path with staged, unstaged, or untracked changes.
type FileChange struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged"`
	Unstaged  bool   `json:"unstaged"`
	Untracked bool   `json:"untracked"`
}

type OverlappingWorktreeFile struct {
	Path      string               `json:"path"`
	Worktrees []WorktreeFileChange `json:"worktrees"`
}

type WorktreeFileChange struct {
	WorktreePath string `json:"worktree_path"`
	Branch       string `json:"branch"`
	Status       string `json:"status"`
	Staged       bool   `json:"staged"`
	Unstaged     bool   `json:"unstaged"`
	Untracked    bool   `json:"untracked"`
}

type Status struct {
	Files []FileChange `json:"files"`
}

type Diff struct {
	Path   string `json:"path"`
	Binary bool   `json:"binary"`
	Text   string `json:"text,omitempty"`
}

type WorktreeFileDiff struct {
	Path    string `json:"path"`
	Area    string `json:"area"`
	Status  string `json:"status"`
	Binary  bool   `json:"binary"`
	Deleted bool   `json:"deleted"`
	Renamed bool   `json:"renamed"`
	OldPath string `json:"old_path,omitempty"`
	Diff    string `json:"diff,omitempty"`
}

type Commit struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
}

// FileHistoryEntry describes one commit that changed a file, following its
// history across detected renames.
type FileHistoryEntry struct {
	Hash         string `json:"hash"`
	Subject      string `json:"subject"`
	Author       string `json:"author"`
	Date         string `json:"date"`
	Status       string `json:"status"`
	Path         string `json:"path"`
	PreviousPath string `json:"previous_path"`
}

// HistoricalFile contains a file's raw contents at a specific commit.
type HistoricalFile struct {
	Commit string `json:"commit"`
	Path   string `json:"path"`
	Data   []byte `json:"data"`
}

type ComparedFile struct {
	Path   string `json:"path"`
	Status string `json:"status"`
	Binary bool   `json:"binary"`
	Diff   string `json:"diff,omitempty"`
}

type Comparison struct {
	Target  string         `json:"target"`
	Commits []Commit       `json:"commits"`
	Files   []ComparedFile `json:"files"`
}

type WorktreeCommitComparison struct {
	First         WorktreeCommitSide `json:"first"`
	Second        WorktreeCommitSide `json:"second"`
	MergeBase     string             `json:"merge_base,omitempty"`
	HasCommonBase bool               `json:"has_common_base"`
	SameHead      bool               `json:"same_head"`
	FirstOnly     []WorktreeCommit   `json:"first_only"`
	SecondOnly    []WorktreeCommit   `json:"second_only"`
}

type WorktreeCommitSide struct {
	Path       string       `json:"path"`
	Branch     string       `json:"branch"`
	Head       string       `json:"head"`
	Detached   bool         `json:"detached"`
	IsMain     bool         `json:"is_main"`
	Dirty      bool         `json:"dirty"`
	DirtyFiles []FileChange `json:"dirty_files"`
}

type WorktreeCommit struct {
	Hash    string `json:"hash"`
	Subject string `json:"subject"`
	// Files lists changes from the commit's first parent, or from an empty tree for a root commit.
	Files []ComparedCommitFile `json:"files"`
}

type ComparedCommitFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"`
	OldPath string `json:"old_path,omitempty"`
}
