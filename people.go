package main

import (
	"slices"
	"strings"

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

// detailPanel is GitHub's sidebar beside a conversation: who reviews and
// who is assigned, the labels, the milestone and who takes part.
func (a *App) detailPanel(c *ui.Context, pal *palette) {
	issue := a.detail.Issue
	loaded := a.detailLoaded
	ui.Scroll(c.Key("detail_panel")).Width(detailPanelWidth).Shrink(0).Padding(14, 18, 24, 16).Children(func() {
		ui.Column(c).Gap(0).Children(func() {
			if issue.Kind == KindPRs {
				panelSection(c, pal, "Reviewers", func() {
					switch {
					case len(issue.Reviewers) > 0:
						for _, r := range issue.Reviewers {
							a.reviewerRow(c, pal, issue, r)
						}
					case loaded:
						panelEmpty(c, pal, "No reviews")
					default:
						panelEmpty(c, pal, "Loading…")
					}
				})
			}
			panelSection(c, pal, "Assignees", func() {
				if len(issue.Assignees) == 0 {
					panelEmpty(c, pal, "No one assigned")
				}
				for _, login := range issue.Assignees {
					a.personRow(c, pal, issue, login, func() {})
				}
			})
			panelSection(c, pal, "Labels", func() {
				if len(issue.Labels) == 0 {
					panelEmpty(c, pal, "None yet")
					return
				}
				ui.Row(c).Wrap().Gap(6).Children(func() {
					for _, l := range issue.Labels {
						labelPill(c, l)
					}
				})
			})
			panelSection(c, pal, "Milestone", func() {
				if issue.Milestone == "" {
					panelEmpty(c, pal, "No milestone")
					return
				}
				ui.Text(c, issue.Milestone).FontSize(13).TextColor(pal.text)
			})
			if len(issue.Participants) > 0 {
				panelSection(c, pal, plural(len(issue.Participants), "participant"), func() {
					ui.Row(c).Wrap().Gap(4).Children(func() {
						for _, login := range issue.Participants {
							ui.Avatar(c, login, a.ws.avatar(issue.Avatars[login])).Size(24, 24).Tooltip(login)
						}
					})
				})
			}
		})
	})
}

func panelSection(c *ui.Context, pal *palette, title string, body func()) {
	ui.Column(c).Gap(8).Padding(12, 0).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(650).TextColor(pal.textMuted)
		body()
	})
	ui.Box(c).Height(1).FillWidth().Background(pal.divider)
}

func panelEmpty(c *ui.Context, pal *palette, text string) {
	ui.Text(c, text).FontSize(13).TextColor(pal.textFaint)
}

func (a *App) personRow(c *ui.Context, pal *palette, issue Issue, login string, trailing func()) {
	ui.Row(c).Gap(8).AlignItems(ui.Center).MinHeight(24).Children(func() {
		ui.Avatar(c, login, a.ws.avatar(issue.Avatars[login])).Size(20, 20).Shrink(0)
		ui.Text(c, login).FontSize(13).FontWeight(550).TextColor(pal.text).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
		trailing()
	})
}

func (a *App) reviewerRow(c *ui.Context, pal *palette, issue Issue, r Reviewer) {
	trailing := func() {
		if r.CodeOwner {
			ui.Icon(c, iconShield).Size(13, 13).TextColor(pal.textMuted).Shrink(0).Tooltip("Code owner")
		}
		svg, color, tip := reviewerState(pal, r)
		ui.Icon(c, svg).Size(14, 14).TextColor(color).Shrink(0).Tooltip(tip)
	}
	if !r.Team {
		a.personRow(c, pal, issue, r.name(), trailing)
		return
	}
	ui.Row(c).Gap(8).AlignItems(ui.Center).MinHeight(24).Children(func() {
		ui.Row(c).Size(20, 20).Radius(5).Center().Background(pal.chip).Shrink(0).Children(func() {
			ui.Icon(c, iconTeam).Size(13, 13).TextColor(pal.textMuted)
		})
		ui.Text(c, r.name()).FontSize(13).FontWeight(550).TextColor(either(r.Login == "", pal.textMuted, pal.text)).
			SingleLine().TruncateMiddle().Grow(1).MinWidth(0).Tooltip(r.name())
		trailing()
	})
}

func reviewerState(pal *palette, r Reviewer) (*ui.SVG, ui.Color, string) {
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
