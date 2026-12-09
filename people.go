package main

import (
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Reviewer is a person or team asked to review a pull request, or who has.
// A team's Login is its org/slug; an empty one is a team the account
// cannot see.
type Reviewer struct {
	Login     string
	Team      bool `json:",omitempty"`
	CodeOwner bool `json:",omitempty"`
	// State is the latest review's verdict, empty while it is asked for.
	State string `json:",omitempty"`
}

func (r Reviewer) requested() bool { return r.State == "" }

func (r Reviewer) name() string {
	switch {
	case r.Login != "":
		return r.Login
	case r.Team:
		return "A team you cannot see"
	}
	return "ghost"
}

const reviewRequestFields = `reviewRequests(first: 30) { nodes { asCodeOwner requestedReviewer { __typename
        ... on User { login avatarUrl(size: 80) } ... on Bot { login avatarUrl(size: 80) }
        ... on Mannequin { login avatarUrl(size: 80) } ... on Team { combinedSlug avatarUrl(size: 80) } } } }`

const prPeopleFields = reviewRequestFields + `
      latestReviews(first: 30) { nodes { state ` + authorFields + ` } }
      participants(first: 30) { nodes { login avatarUrl(size: 80) } }`

const issuePeopleFields = `participants(first: 30) { nodes { login avatarUrl(size: 80) } }`

type gqlReviewRequest struct {
	AsCodeOwner       bool `json:"asCodeOwner"`
	RequestedReviewer *struct {
		Typename     string `json:"__typename"`
		Login        string `json:"login"`
		CombinedSlug string `json:"combinedSlug"`
		AvatarURL    string `json:"avatarUrl"`
	} `json:"requestedReviewer"`
}

type gqlPeople struct {
	ReviewRequests *struct {
		Nodes []gqlReviewRequest `json:"nodes"`
	} `json:"reviewRequests"`
	LatestReviews *struct {
		Nodes []struct {
			State  string    `json:"state"`
			Author *gqlLogin `json:"author"`
		} `json:"nodes"`
	} `json:"latestReviews"`
	Participants *struct {
		Nodes []gqlLogin `json:"nodes"`
	} `json:"participants"`
}

// people fills in who issue's page lists: the reviewers, asked first, then
// those who have reviewed, the participants, and everyone's picture.
func (n gqlIssue) people(issue *Issue) {
	avatars := map[string]string{}
	picture := func(login, url string) {
		if login != "" && url != "" {
			avatars[login] = url
		}
	}
	for _, a := range n.Assignees.Nodes {
		picture(a.Login, a.AvatarURL)
	}
	if n.ReviewRequests != nil {
		for _, rr := range n.ReviewRequests.Nodes {
			r := Reviewer{Team: true, CodeOwner: rr.AsCodeOwner}
			if who := rr.RequestedReviewer; who != nil {
				r.Team = who.Typename == "Team"
				r.Login = either(r.Team, who.CombinedSlug, who.Login)
				picture(r.Login, who.AvatarURL)
			}
			issue.Reviewers = append(issue.Reviewers, r)
		}
	}
	if n.LatestReviews != nil {
		for _, lr := range n.LatestReviews.Nodes {
			who := login(lr.Author)
			if who == "" || slices.ContainsFunc(issue.Reviewers, func(r Reviewer) bool { return !r.Team && strings.EqualFold(r.Login, who) }) {
				continue
			}
			issue.Reviewers = append(issue.Reviewers, Reviewer{Login: who, State: lr.State})
			picture(who, avatarURL(lr.Author))
		}
	}
	if n.Participants != nil {
		for _, p := range n.Participants.Nodes {
			issue.Participants = append(issue.Participants, p.Login)
			picture(p.Login, p.AvatarURL)
		}
	}
	if len(avatars) > 0 {
		issue.Avatars = avatars
	}
}

// requestedFrom is who issue asks to review: logins and team slugs.
func requestedFrom(issue Issue) []string {
	var out []string
	for _, r := range issue.Reviewers {
		if r.requested() {
			out = append(out, r.name())
		}
	}
	return out
}

// ---- The panel ----

const detailPanelWidth = 260

// panelPeople is what the panel shows of an item, which makes it anew as
// it changes.
type panelPeople struct {
	kind         ItemKind
	loaded       bool
	reviewers    []Reviewer
	assignees    []string
	labels       []Label
	milestone    string
	participants []string
	avatars      map[string]string
}

// detailPanel is GitHub's sidebar beside a conversation: who reviews and
// who is assigned, the labels, the milestone and who takes part.
func (a *App) detailPanel(pal *palette) {
	people := func() any {
		issue := a.detail.Issue
		return panelPeople{kind: issue.Kind, loaded: a.detailLoaded, reviewers: issue.Reviewers, assignees: issue.Assignees,
			labels: issue.Labels, milestone: issue.Milestone, participants: issue.Participants, avatars: issue.Avatars}
	}
	ui.ScrollView().Style(s.Width(detailPanelWidth), s.NoShrink(true), s.Padding(14, 18, 24, 16)).Children(func() {
		ui.Column().Style(s.Gap(0)).Children(func() {
			on(people, func(v any) { a.panelSections(pal, v.(panelPeople)) })
		})
	})
}

func (a *App) panelSections(pal *palette, p panelPeople) {
	if p.kind == KindPRs {
		panelSection(pal, "Reviewers", func() {
			switch {
			case len(p.reviewers) > 0:
				for _, r := range p.reviewers {
					a.reviewerRow(pal, p.avatars, r)
				}
			case p.loaded:
				panelEmpty(pal, "No reviews")
			default:
				panelEmpty(pal, "Loading…")
			}
		})
	}
	panelSection(pal, "Assignees", func() {
		if len(p.assignees) == 0 {
			panelEmpty(pal, "No one assigned")
		}
		for _, login := range p.assignees {
			a.personRow(pal, p.avatars, login, func() {})
		}
	})
	panelSection(pal, "Labels", func() {
		if len(p.labels) == 0 {
			panelEmpty(pal, "None yet")
			return
		}
		ui.Row().Style(s.Wrap(true), s.Gap(6)).Children(func() {
			for _, l := range p.labels {
				labelPill(l)
			}
		})
	})
	panelSection(pal, "Milestone", func() {
		if p.milestone == "" {
			panelEmpty(pal, "No milestone")
			return
		}
		ui.Text(p.milestone).Style(s.FontSize(13), s.TextColor(pal.text))
	})
	if len(p.participants) > 0 {
		panelSection(pal, plural(len(p.participants), "participant"), func() {
			ui.Row().Style(s.Wrap(true), s.Gap(4)).Children(func() {
				for _, login := range p.participants {
					a.personAvatar(login, p.avatars[login], 24, login)
				}
			})
		})
	}
}

// personAvatar is login's picture, side DIPs wide, from url once it has
// loaded, and their initials until then.
func (a *App) personAvatar(login, url string, side float32, tip string) {
	on(func() *ui.Bitmap { return a.ws.avatar(url) }, func(bmp *ui.Bitmap) {
		el := ui.Avatar(login, bmp).Style(s.Width(side), s.Height(side), s.NoShrink(true))
		if tip != "" {
			el.Tooltip(tip)
		}
	})
}

func panelSection(pal *palette, title string, body func()) {
	ui.Column().Style(s.Gap(8), s.Padding(12, 0)).Children(func() {
		ui.Text(title).Style(s.FontSize(12), s.FontWeight(650), s.TextColor(pal.textMuted))
		body()
	})
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(pal.divider))
}

func panelEmpty(pal *palette, text string) {
	ui.Text(text).Style(s.FontSize(13), s.TextColor(pal.textFaint))
}

func (a *App) personRow(pal *palette, avatars map[string]string, login string, trailing func()) {
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinHeight(24)).Children(func() {
		a.personAvatar(login, avatars[login], 20, "")
		ui.Text(login).Style(s.FontSize(13), s.FontWeight(550), s.TextColor(pal.text), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
		trailing()
	})
}

func (a *App) reviewerRow(pal *palette, avatars map[string]string, r Reviewer) {
	trailing := func() {
		if r.CodeOwner {
			ui.Icon(iconShield).Style(s.Width(13), s.Height(13), s.TextColor(pal.textMuted), s.NoShrink(true)).Tooltip("Code owner")
		}
		svg, color, tip := reviewerState(pal, r)
		ui.Icon(svg).Style(s.Width(14), s.Height(14), s.TextColor(color), s.NoShrink(true)).Tooltip(tip)
	}
	if !r.Team {
		a.personRow(pal, avatars, r.name(), trailing)
		return
	}
	ui.Row().Style(s.Gap(8), s.Align(s.Center), s.MinHeight(24)).Children(func() {
		ui.Row().Style(s.Width(20), s.Height(20), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Background(pal.chip), s.NoShrink(true)).Children(func() {
			ui.Icon(iconTeam).Style(s.Width(13), s.Height(13), s.TextColor(pal.textMuted))
		})
		ui.Text(r.name()).Style(s.FontSize(13), s.FontWeight(550), s.TextColor(either(r.Login == "", pal.textMuted, pal.text)), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).TruncateMiddle().Tooltip(r.name())
		trailing()
	})
}

func reviewerState(pal *palette, r Reviewer) (*ui.SVG, s.Color, string) {
	switch r.State {
	case "APPROVED":
		return iconCheck, pal.addText, "Approved"
	case "CHANGES_REQUESTED":
		return iconFile, pal.delText, "Requested changes"
	case "COMMENTED":
		return iconComment, pal.textMuted, "Commented"
	case "DISMISSED":
		return iconX, pal.textFaint, "Review dismissed"
	}
	return iconDot, pal.attention, "Awaiting review"
}
