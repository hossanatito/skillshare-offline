//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hossanatito/skillshare-offline/internal/redact"
	"github.com/hossanatito/skillshare-offline/internal/skillshare"
)

// TeacherView is a teacher's profile as the page shows it, for picking which
// of its classes to add.
type TeacherView struct {
	Name     string             `json:"name"`
	Username string             `json:"username"`
	URL      string             `json:"url"`
	Classes  []TeacherClassView `json:"classes"`
}

// TeacherClassView is one class of a teacher's profile.
type TeacherClassView struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	Duration string `json:"duration"`
	Students string `json:"students"`
	Section  string `json:"section"`
	// InList says the class is in the list of classes already.
	InList bool `json:"inList"`
}

// FindTeacher reads the profile of the teacher whose address is given and
// lists its classes, marking those in the list already. The ones picked are
// added with AddMany, like pasted addresses.
func (s *Service) FindTeacher(address string) (TeacherView, error) {
	username, err := skillshare.ParseTeacherURL(address)
	if err != nil {
		return TeacherView{}, err
	}
	// A profile shows the same classes signed in or not, so the cookies are
	// sent when there are some, and not asked for.
	cookies, err := s.cookies()
	if err != nil {
		cookies = ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	profile, err := skillshare.NewClient(cookies).FetchTeacher(ctx, username)
	if errors.Is(err, skillshare.ErrBlocked) {
		return TeacherView{}, errBlocked
	}
	if err != nil {
		return TeacherView{}, redact.Error(err)
	}
	return teacherView(profile, s.classIDs()), nil
}

// errBlocked is what the page is told when Cloudflare turns the app away
// from the website. The page knows it by its start and offers the way
// round: the browser, which Cloudflare lets in, hands the page over.
var errBlocked = errors.New("Skillshare's bot protection turned the app away from the profile page")

// ReadTeacherPage lists the classes of a profile page the browser saved, or
// whose source was copied from it: the way round Skillshare's bot
// protection, which lets the browser in.
func (s *Service) ReadTeacherPage(html string) (TeacherView, error) {
	profile, err := skillshare.ParseTeacherPage([]byte(html))
	if err != nil {
		return TeacherView{}, fmt.Errorf("that isn't a teacher's profile page: %w", err)
	}
	return teacherView(profile, s.classIDs()), nil
}

// PickTeacherPage asks for a profile page saved from the browser and lists
// its classes. It returns nothing when the dialog was dismissed.
func (s *Service) PickTeacherPage() (*TeacherView, error) {
	path, err := s.pickFile("Choose the teacher's page you saved", "Web page", "*.html;*.htm")
	if err != nil || path == "" {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > maxSavedPage {
		return nil, fmt.Errorf("%s is too big for a profile page", filepath.Base(path))
	}
	page, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	view, err := s.ReadTeacherPage(string(page))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return &view, nil
}

// maxSavedPage is the largest saved page read. Profile pages are about a
// megabyte.
const maxSavedPage = 32 << 20

// classIDs is the set of classes in the list.
func (s *Service) classIDs() map[int]bool {
	ids := map[int]bool{}
	for _, v := range s.queue.Views() {
		if v.ClassID != 0 {
			ids[v.ClassID] = true
		}
	}
	return ids
}

// teacherView is what the page is shown of a profile.
func teacherView(p *skillshare.Profile, inList map[int]bool) TeacherView {
	view := TeacherView{Name: p.Name, Username: p.Username, URL: p.URL, Classes: []TeacherClassView{}}
	for _, c := range p.Classes {
		view.Classes = append(view.Classes, TeacherClassView{
			ID: c.ID, Title: c.Title, URL: c.URL, Duration: c.Duration,
			Students: c.Students, Section: c.Section, InList: inList[c.ID],
		})
	}
	return view
}
