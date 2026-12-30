package gateway

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/past5/communitytokens.org/web"
)

// mailbox is the folder through which the gateway mails the steward (ADR 0090). The gateway reaches loopback
// alone, so it writes each mail as a file into out, and the unit ct-alert sends it and deletes the file, or
// moves it to refused. An empty dir, or one without out, means that the mails are off.
type mailbox struct{ dir string }

// mail is one file. Its first line is the subject, then comes an empty line, then the text.
type mail struct {
	Name          string // of the file, a to z, digits and hyphens
	Subject, Text string
}

func (m mailbox) out() string { return filepath.Join(m.dir, "out") }

// on reports whether the folder is there.
func (m mailbox) on() bool {
	if m.dir == "" {
		return false
	}
	info, err := os.Stat(m.out())
	return err == nil && info.IsDir()
}

// put writes a mail through a rename, so that the unit never sees half of one.
func (m mailbox) put(x mail) error {
	// The unit takes files that end in .mail and leaves this one until it has that name.
	half := filepath.Join(m.out(), x.Name+".new")
	_ = os.Remove(half) // of a try that broke off
	// The unit may write in this folder and it reaches the internet, so the gateway makes the file itself and
	// follows no link that stands there. The unit's user reads it as the folder's group.
	f, err := os.OpenFile(half, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640) //nolint:gosec // G302, G304: the group is the unit's, and the gateway made the name
	if err != nil {
		return err
	}
	_, err = f.WriteString(x.Subject + "\n\n" + x.Text)
	if err = errors.Join(err, f.Chmod(0o640), f.Close()); err != nil { // the gateway's umask left the group out
		return errors.Join(err, os.Remove(half))
	}
	if err := os.Rename(half, filepath.Join(m.out(), x.Name+".mail")); err != nil {
		return errors.Join(err, os.Remove(half))
	}
	return nil
}

// files are the mails in one of the folders.
func (m mailbox) files(folder string) []fs.DirEntry {
	all, err := os.ReadDir(filepath.Join(m.dir, folder))
	if err != nil {
		return nil
	}
	var out []fs.DirEntry
	for _, f := range all {
		if strings.HasSuffix(f.Name(), ".mail") {
			out = append(out, f)
		}
	}
	return out
}

// How long a mail waits for the unit, and how long one that the mail service refused stays to be looked at.
const (
	mailWaits   = 3 * 24 * time.Hour
	mailRefused = 7 * 24 * time.Hour
)

// mailLate is how long a mail waits before the unit counts as stuck. It looks each minute, and a mail that waits
// longer says that the topic is missing or that AWS refuses this server.
const mailLate = 15 * time.Minute

// sends reports whether a mail written now goes out, as far as the folder tells: one went before, and none is
// stuck. The times of files are the wall clock's.
func (m mailbox) sends() bool {
	if !m.on() {
		return false
	}
	if _, err := os.Stat(filepath.Join(m.dir, lastMail)); err != nil {
		return false
	}
	for _, f := range m.files("out") {
		if info, err := f.Info(); err == nil && time.Since(info.ModTime()) >= mailLate {
			return false
		}
	}
	return true
}

// prune deletes the mails that are too old. An error leaves one for the next time.
func (m mailbox) prune(now time.Time) {
	if !m.on() {
		return
	}
	for folder, most := range map[string]time.Duration{"out": mailWaits, "refused": mailRefused} {
		files, err := os.ReadDir(filepath.Join(m.dir, folder))
		if err != nil {
			continue // the unit makes refused with the first one
		}
		for _, f := range files {
			if info, err := f.Info(); err == nil && !f.IsDir() && now.Sub(info.ModTime()) > most {
				_ = os.Remove(filepath.Join(m.dir, folder, f.Name())) // the unit may have been first
			}
		}
	}
}

// lastMail is the file that the unit touches with each mail that went out.
const lastMail = "last-sent"

// state says how the mails stand, for the desk's first page.
func (m mailbox) state(now time.Time) web.DeskMails {
	s := web.DeskMails{On: m.on()}
	if !s.On {
		return s
	}
	s.Waiting, s.Refused = len(m.files("out")), len(m.files("refused"))
	if info, err := os.Stat(filepath.Join(m.dir, lastMail)); err == nil {
		s.Last = deskTime(info.ModTime(), now)
	}
	return s
}
