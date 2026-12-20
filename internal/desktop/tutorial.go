package desktop

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

const (
	tutorialPrefix   = "splitpad-tutorial-"
	tutorialShared   = "shared"
	tutorialMaterial = "synthetic.spad"
)

var (
	tutorialHomes      = [...]string{"A", "B"}
	tutorialRegistries = [...]string{"registry-A", "registry-B"}
	errTutorialCreate  = errors.New("无法创建练习工作区，请检查本机临时目录后重试")
	errTutorialClosed  = errors.New("请先开始练习")
	errTutorialClean   = errors.New("未能安全清理本次练习的临时数据")
	errTutorialChanged = errors.New("练习目录已变更、包含链接或不可用，请检查后重试")
	errTutorialPath    = errors.New("练习只能使用本人的练习目录和共享目录，配对时可选择对方的配对文件")
)

// Tutorial owns temporary storage only. Copies share the same lifetime.
// Role 0 is 小林 (A), role 1 is 小夏 (B).
type Tutorial struct {
	session *tutorialSession
}

type tutorialSession struct {
	mu           sync.Mutex
	closed       bool
	parent, root *os.Root
	name         string
	info         os.FileInfo
	dirs         map[string]os.FileInfo
	pins         []*os.Root
}

// NewTutorial prepares empty homes and registries, and one 256 KiB synthetic
// practice file. The caller chooses the material and runs normal desktop actions.
func NewTutorial() (*Tutorial, error) {
	base := filepath.Clean(os.TempDir())
	if !tutorialBase(base) {
		return nil, errTutorialCreate
	}
	parent, err := os.OpenRoot(base)
	if err != nil {
		return nil, errTutorialCreate
	}
	name := tutorialPrefix + rand.Text()
	if err := parent.Mkdir(name, 0700); err != nil {
		parent.Close()
		return nil, errTutorialCreate
	}
	s := &tutorialSession{parent: parent, name: name, dirs: make(map[string]os.FileInfo)}
	if err := s.init(); err != nil {
		return nil, errors.Join(errTutorialCreate, s.close())
	}
	return &Tutorial{session: s}, nil
}

// Do not create a workspace through a redirected temporary directory. On
// Windows check ancestors too, since a junction can even redirect a local drive.
func tutorialBase(base string) bool {
	if !LocalPath(base) {
		return false
	}
	for {
		info, err := os.Lstat(base)
		if err != nil || !tutorialDirectory(info) {
			return false
		}
		parent := filepath.Dir(base)
		if runtime.GOOS != "windows" || parent == base {
			return true
		}
		base = parent
	}
}

func (s *tutorialSession) init() error {
	var err error
	s.info, err = s.parent.Lstat(s.name)
	if err != nil || !tutorialDirectory(s.info) {
		return errTutorialCreate
	}
	s.root, err = s.parent.OpenRoot(s.name)
	if err != nil {
		return err
	}
	original, err := s.root.Lstat(".")
	if err != nil || !os.SameFile(s.info, original) {
		return errTutorialCreate
	}
	for _, name := range []string{
		tutorialHomes[0], tutorialHomes[1], tutorialRegistries[0], tutorialRegistries[1], tutorialShared,
	} {
		if err := s.root.Mkdir(name, 0700); err != nil {
			return err
		}
		info, err := s.root.Lstat(name)
		if err != nil || !tutorialDirectory(info) {
			s.root.Remove(name) // No files have been written here yet.
			return errTutorialCreate
		}
		s.dirs[name] = info
		// Prevent Unix inode reuse. Windows Lstat on an os.Root captures the
		// file ID immediately, and open child handles block ancestor renames.
		if runtime.GOOS != "windows" {
			pin, err := s.root.OpenRoot(name)
			if err != nil {
				return err
			}
			s.pins = append(s.pins, pin)
		}
	}
	if !s.intact() {
		return errTutorialChanged
	}
	data := make([]byte, 256<<10)
	defer clear(data)
	if _, err := rand.Read(data); err != nil {
		return err
	}
	f, err := s.root.OpenFile(filepath.Join(tutorialShared, tutorialMaterial), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// Desktop actions use absolute paths. Also verify that the visible path still
// reaches the directory held by the original temporary-directory handle.
func (s *tutorialSession) intact() bool {
	current, err := os.Lstat(s.root.Name())
	return err == nil && tutorialDirectory(current) && os.SameFile(s.info, current) && s.ownsDirs(false)
}

// Check all five identities before removing anything. A retry may find some
// directories already removed by the previous attempt.
func (s *tutorialSession) ownsDirs(cleaning bool) bool {
	for name, original := range s.dirs {
		current, err := s.root.Lstat(name)
		if cleaning && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !tutorialDirectory(current) || !os.SameFile(original, current) {
			return false
		}
	}
	return true
}

func (t *Tutorial) path(name string) string {
	if t == nil || t.session == nil {
		return ""
	}
	s := t.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ""
	}
	return filepath.Join(s.root.Name(), name)
}

// Home is the parent in which this person may create named books.
func (t *Tutorial) Home(who int) string {
	if who < 0 || who >= len(tutorialHomes) {
		return ""
	}
	return t.path(tutorialHomes[who])
}

// Registry is this person's private ledger root, separate from selectable paths.
func (t *Tutorial) Registry(who int) string {
	if who < 0 || who >= len(tutorialRegistries) {
		return ""
	}
	return t.path(tutorialRegistries[who])
}

// Shared holds files that both participants can select.
func (t *Tutorial) Shared() string { return t.path(tutorialShared) }

// Material returns the synthetic input file for manual selection.
func (t *Tutorial) Material() string { return t.path(filepath.Join(tutorialShared, tutorialMaterial)) }

// Check is a preflight for every preview and commit. Only paths[0] can be a
// peer exchange input. Pass "" in that slot for every action except link.
// Serialize actions with Close and keep the tree private throughout the action:
// the caller reopens paths after Check returns.
func (t *Tutorial) Check(who int, home string, paths ...string) error {
	if t == nil || t.session == nil {
		return errTutorialClosed
	}
	s := t.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errTutorialClosed
	}
	if who < 0 || who >= len(tutorialHomes) {
		return errors.New("请选择小林或小夏")
	}
	if !s.intact() {
		return errTutorialChanged
	}
	own := filepath.Join(s.root.Name(), tutorialHomes[who])
	peer := filepath.Join(s.root.Name(), tutorialHomes[1-who])
	shared := filepath.Join(s.root.Name(), tutorialShared)
	var exchange string
	if home != "" && !tutorialBelow(own, home) {
		return errTutorialPath
	}
	for i, path := range paths {
		if path == "" || tutorialBelow(own, path) || tutorialBelow(shared, path) {
			continue
		}
		if i != 0 || filepath.Base(path) != station.ExchangeName || !tutorialBelow(peer, path) {
			return errTutorialPath
		}
		exchange = path
	}
	// Include implicit inputs (volumes, keys, bundles and ledger files), even
	// when the only explicit argument is a book directory or a new output.
	if err := s.checkTree(false); err != nil {
		return errTutorialChanged
	}
	if home != "" {
		info, err := os.Lstat(home)
		if !errors.Is(err, os.ErrNotExist) && (err != nil || !tutorialDirectory(info)) {
			return errTutorialPath
		}
	}
	if exchange != "" {
		info, err := os.Lstat(exchange)
		if err != nil || !info.Mode().IsRegular() {
			return errTutorialPath
		}
	}
	return nil
}

// Require a real component boundary and reject traversal before cleaning. A
// Windows trailing dot/space can turn a seemingly ordinary component into '..'.
func tutorialBelow(dir, path string) bool {
	path = filepath.FromSlash(path)
	rel, ok := strings.CutPrefix(path, dir+string(filepath.Separator))
	if !ok || !LocalPath(path) || filepath.Clean(path) != path || !filepath.IsLocal(rel) {
		return false
	}
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		if strings.TrimRight(part, " .") != part {
			return false
		}
	}
	return true
}

func (s *tutorialSession) checkTree(cleaning bool) error {
	return fs.WalkDir(s.root.FS(), ".", func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == "." {
			return nil
		}
		info, err := s.root.Lstat(path)
		if err != nil || !s.safeEntry(path, info, cleaning) {
			return errTutorialChanged
		}
		return nil
	})
}

// Close disables all copies immediately. After a failed removal, callers may
// retry cleanup without reactivating the exercise.
func (t *Tutorial) Close() error {
	if t == nil || t.session == nil {
		return nil
	}
	s := t.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.close()
}

func (s *tutorialSession) close() error {
	s.closed = true
	if s.parent == nil {
		return nil
	}
	if !strings.HasPrefix(s.name, tutorialPrefix) || s.name == tutorialPrefix || filepath.Base(s.name) != s.name {
		return errTutorialClean
	}
	current, err := s.parent.Lstat(s.name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// A renamed workspace can still contain private data. Allow retry
		// after restoring the original name, without searching for it.
		if s.root != nil {
			entries, e := fs.ReadDir(s.root.FS(), ".")
			if len(entries) != 0 || (e != nil && !errors.Is(e, os.ErrNotExist)) {
				return errTutorialClean
			}
		}
	case err != nil || !tutorialDirectory(current):
		return errTutorialClean
	case s.info == nil || s.root == nil:
		err = s.parent.Remove(s.name) // Initialization stopped before creating any children.
	case !os.SameFile(s.info, current):
		return errTutorialClean
	default:
		// Remove only the original subtrees, relative to the pinned root.
		// Root.RemoveAll unlinks links but can cross Unix mount points.
		if !s.ownsDirs(true) || (runtime.GOOS != "windows" && s.checkTree(true) != nil) {
			return errTutorialClean
		}
		for name, original := range s.dirs {
			info, e := s.root.Lstat(name)
			if errors.Is(e, os.ErrNotExist) {
				continue
			}
			if e != nil || !tutorialDirectory(info) || !os.SameFile(original, info) || s.root.RemoveAll(name) != nil {
				return errTutorialClean
			}
		}
		err = s.parent.Remove(s.name)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errTutorialClean
	}
	err = nil
	for _, pin := range s.pins {
		err = errors.Join(err, pin.Close())
	}
	if s.root != nil {
		err = errors.Join(err, s.root.Close())
	}
	err = errors.Join(err, s.parent.Close())
	s.parent = nil
	if err != nil {
		return errTutorialClean
	}
	return nil
}
