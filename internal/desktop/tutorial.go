package desktop

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ytdshhxy1215/splitpad/internal/station"
)

const tutorialPrefix = "splitpad-tutorial-"

var (
	errTutorialCreate = errors.New("无法创建练习密码本，请检查本机临时目录后重试")
	errTutorialClosed = errors.New("请先新建练习密码本")
	errTutorialClean  = errors.New("未能安全清理本次练习的临时数据")
)

// Tutorial is a single two-person exercise. Copies share the same turn and lifetime.
type Tutorial struct {
	session *tutorialSession
}

type tutorialStep uint8

const (
	tutorialClosed tutorialStep = iota
	tutorialPair
	tutorialSend
	tutorialReceive
)

type tutorialSession struct {
	mu     sync.Mutex
	step   tutorialStep
	parent *os.Root
	dir    string
	info   os.FileInfo

	sender, receiver station.Profile
	fpA, fpB         string
}

// NewTutorial uses 256 KiB of synthetic system randomness (crypto/rand) only.
// 仅供练习，合成材料不代表正式的物理熵来源。退出练习时须调用 Close。
func NewTutorial() (*Tutorial, error) {
	base, err := filepath.Abs(os.TempDir())
	if err != nil || !LocalPath(base) {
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
	s := &tutorialSession{parent: parent, dir: filepath.Join(base, name)}
	s.info, err = parent.Lstat(name)
	if err != nil || !s.info.IsDir() || !s.ownsDir() || s.init() != nil {
		return nil, errors.Join(errTutorialCreate, s.close())
	}
	s.step = tutorialPair
	return &Tutorial{session: s}, nil
}

func (s *tutorialSession) init() error {
	// Both Init calls copy the same fresh material and generate independent identities.
	source := filepath.Join(s.dir, "synthetic.spad")
	pad := make([]byte, 256<<10)
	defer clear(pad)
	if _, err := rand.Read(pad); err != nil {
		return err
	}
	if err := station.Publish(source, pad); err != nil {
		return err
	}
	s.sender = station.Profile{Home: filepath.Join(s.dir, "A"), Registry: filepath.Join(s.dir, "registry-A")}
	s.receiver = station.Profile{Home: filepath.Join(s.dir, "B"), Registry: filepath.Join(s.dir, "registry-B")}
	var err error
	if s.fpA, err = s.sender.Init('A', source); err != nil {
		return err
	}
	if s.fpB, err = s.receiver.Init('B', source); err != nil {
		return err
	}
	return os.Remove(source)
}

// Station uses absolute paths. Check that they still lead to our private directory
// before each step, even if the system temporary directory has been redirected.
func (s *tutorialSession) ownsDir() bool {
	current, err := os.Lstat(s.dir)
	return err == nil && current.IsDir() && os.SameFile(s.info, current)
}

func (t *Tutorial) lock() (*tutorialSession, error) {
	if t == nil || t.session == nil {
		return nil, errTutorialClosed
	}
	s := t.session
	s.mu.Lock()
	if s.step == tutorialClosed {
		s.mu.Unlock()
		return nil, errTutorialClosed
	}
	if !s.ownsDir() {
		s.mu.Unlock()
		return nil, errors.New("练习目录已变更或不可用，请重新开始练习")
	}
	return s, nil
}

// Pair simulates exchanging both records and checking both fingerprints in person.
func (t *Tutorial) Pair() error {
	s, err := t.lock()
	if err != nil {
		return err
	}
	defer s.mu.Unlock()
	if s.step != tutorialPair {
		return errors.New("双方已完成线下交换")
	}
	a, b := s.sender, s.receiver
	if a.Link(filepath.Join(b.Home, station.ExchangeName), s.fpB) != nil ||
		b.Link(filepath.Join(a.Home, station.ExchangeName), s.fpA) != nil {
		// Link may already have claimed one side. Never retry a partial pair.
		return errors.Join(errors.New("线下交换失败，请重新开始练习"), s.close())
	}
	s.step = tutorialSend
	return nil
}

// Encrypt sends as A first, then as the last successful recipient.
func (t *Tutorial) Encrypt(plain string) (cipher string, cost uint64, err error) {
	r, err := t.text(false, plain)
	return r.Output, r.Cost, err
}

// Decrypt accepts edited input. A failed attempt leaves the same recipient ready.
func (t *Tutorial) Decrypt(cipher string) (plain string, duplicate bool, err error) {
	r, err := t.text(true, cipher)
	return r.Output, r.Duplicate, err
}

func (t *Tutorial) text(decrypt bool, input string) (TextResult, error) {
	s, err := t.lock()
	if err != nil {
		return TextResult{}, err
	}
	defer s.mu.Unlock()
	if s.step == tutorialPair {
		return TextResult{}, errors.New("请先完成线下交换")
	}
	if decrypt && s.step != tutorialReceive {
		return TextResult{}, errors.New("请先加密一条练习消息")
	}
	if !decrypt && s.step != tutorialSend {
		return TextResult{}, errors.New("请先切换到对方并解密这条消息")
	}
	p := s.sender
	failure := errors.New("加密失败，请检查文字或缩短内容后重试")
	if decrypt {
		p = s.receiver
		failure = errors.New("解密失败，请核对练习密文后重试")
	}
	// Only this exercise's private profiles can reach the automatic confirmation.
	preview, err := RunText(p, decrypt, input, [32]byte{})
	if err != nil || preview.Confirm == "" || preview.Token == [32]byte{} {
		return TextResult{}, failure
	}
	r, err := RunText(p, decrypt, input, preview.Token)
	if err != nil || r.Confirm != "" {
		return TextResult{Cost: r.Cost}, failure
	}
	if decrypt {
		s.sender, s.receiver = s.receiver, s.sender
		s.step = tutorialSend
	} else {
		s.step = tutorialReceive
	}
	return r, nil
}

// Close stops the exercise. A failed removal can be retried without reactivating it.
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
	s.step = tutorialClosed
	if s.parent == nil {
		return nil
	}
	name := filepath.Base(s.dir)
	if !filepath.IsAbs(s.dir) || s.dir != filepath.Join(s.parent.Name(), name) ||
		!strings.HasPrefix(name, tutorialPrefix) || name == tutorialPrefix {
		return errTutorialClean
	}
	// Anchor removal to the original parent and verify the exact directory identity.
	// If the initial stat failed, nothing was written: only remove an empty directory.
	current, err := s.parent.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// Already removed.
	case err != nil || !current.IsDir():
		return errTutorialClean
	case s.info == nil:
		err = s.parent.Remove(name)
	case name != s.info.Name() || !os.SameFile(s.info, current):
		return errTutorialClean
	default:
		err = s.parent.RemoveAll(name)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return errTutorialClean
	}
	err = s.parent.Close()
	s.parent = nil
	if err != nil {
		return errTutorialClean
	}
	return nil
}
