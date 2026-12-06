// Package github lists the repositories a signed-in account can reach, for Add from GitHub
// (TECH_SPEC 10.2). It makes outbound calls only through the netguard client it is given, and only
// when the person opens or refreshes the list.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// DefaultAPIBase is GitHub's REST API.
const DefaultAPIBase = "https://api.github.com"

const (
	maxBody    = 4 << 20
	maxPages   = 50
	userAgent  = "homebase"
	apiVersion = "2022-11-28"
)

// ErrBadCredentials means GitHub rejected the token (401).
var ErrBadCredentials = errors.New("github rejected the token")

// Client talks to GitHub through HTTP, which must be a netguard client.
type Client struct {
	HTTP    *http.Client
	APIBase string
}

func (c *Client) base() string {
	if c.APIBase != "" {
		return strings.TrimRight(c.APIBase, "/")
	}
	return DefaultAPIBase
}

// User is the account a token belongs to.
type User struct {
	Login     string
	AvatarURL string
	// Classic is true when GitHub sent X-OAuth-Scopes, which classic tokens get. Fine-grained
	// tokens and GitHub App user tokens have no scopes header.
	Classic bool
	Scopes  []string
}

// HasScope reports whether the token grants scope.
func (u User) HasScope(scope string) bool {
	for _, s := range u.Scopes {
		if s == scope {
			return true
		}
	}
	return false
}

// Repo is one repository the account can clone.
type Repo struct {
	Owner       string
	Name        string
	Private     bool
	Description string
}

// StatusError is an answer other than 200 and 401.
type StatusError struct {
	Op     string
	Status int
}

func (e *StatusError) Error() string { return fmt.Sprintf("github %s answered %d", e.Op, e.Status) }

// get sends one GET and decodes the JSON answer into out. It returns the response headers.
func (c *Client) get(ctx context.Context, op, token, rawURL string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("github %s: %w", op, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return resp.Header, ErrBadCredentials
	default:
		return resp.Header, &StatusError{Op: op, Status: resp.StatusCode}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(out); err != nil {
		return resp.Header, fmt.Errorf("github %s: %w", op, err)
	}
	return resp.Header, nil
}

// User asks GitHub who token belongs to.
func (c *Client) User(ctx context.Context, token string) (User, error) {
	var raw struct {
		Login     string `json:"login"`
		AvatarURL string `json:"avatar_url"`
	}
	h, err := c.get(ctx, "user", token, c.base()+"/user", &raw)
	if err != nil {
		return User{}, err
	}
	u := User{Login: raw.Login, AvatarURL: raw.AvatarURL}
	if v, ok := h["X-Oauth-Scopes"]; ok {
		u.Classic = true
		for _, s := range strings.Split(strings.Join(v, ","), ",") {
			if s = strings.TrimSpace(s); s != "" {
				u.Scopes = append(u.Scopes, s)
			}
		}
	}
	if u.Login == "" {
		return User{}, errors.New("github user: empty login")
	}
	return u, nil
}

type rawRepo struct {
	Name        string `json:"name"`
	Private     bool   `json:"private"`
	Description string `json:"description"`
	Owner       struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (r rawRepo) repo() Repo {
	return Repo{Owner: r.Owner.Login, Name: r.Name, Private: r.Private, Description: r.Description}
}

var nextLink = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// pages follows the Link header from first, decoding each page with decode. A next link that
// leaves the API base is not followed, so the token never goes anywhere else.
func (c *Client) pages(ctx context.Context, op, token, first string, decode func(*json.RawMessage) error) error {
	next := first
	for range maxPages {
		var raw json.RawMessage
		h, err := c.get(ctx, op, token, next, &raw)
		if err != nil {
			return err
		}
		if err := decode(&raw); err != nil {
			return fmt.Errorf("github %s: %w", op, err)
		}
		m := nextLink.FindStringSubmatch(h.Get("Link"))
		if m == nil || !strings.HasPrefix(m[1], c.base()+"/") {
			return nil
		}
		next = m[1]
	}
	return nil
}

// AppRepos lists the repositories of every installation a GitHub App user token can reach.
func (c *Client) AppRepos(ctx context.Context, token string) ([]Repo, error) {
	var ids []int64
	err := c.pages(ctx, "installations", token, c.base()+"/user/installations?per_page=100", func(raw *json.RawMessage) error {
		var page struct {
			Installations []struct {
				ID int64 `json:"id"`
			} `json:"installations"`
		}
		if err := json.Unmarshal(*raw, &page); err != nil {
			return err
		}
		for _, in := range page.Installations {
			ids = append(ids, in.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var out []Repo
	for _, id := range ids {
		first := fmt.Sprintf("%s/user/installations/%d/repositories?per_page=100", c.base(), id)
		err := c.pages(ctx, "installation repositories", token, first, func(raw *json.RawMessage) error {
			var page struct {
				Repositories []rawRepo `json:"repositories"`
			}
			if err := json.Unmarshal(*raw, &page); err != nil {
				return err
			}
			for _, r := range page.Repositories {
				out = append(out, r.repo())
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// UserRepos lists the repositories a personal access token can reach.
func (c *Client) UserRepos(ctx context.Context, token string) ([]Repo, error) {
	q := url.Values{"per_page": {"100"}, "affiliation": {"owner,collaborator,organization_member"}}
	var out []Repo
	err := c.pages(ctx, "user repositories", token, c.base()+"/user/repos?"+q.Encode(), func(raw *json.RawMessage) error {
		var page []rawRepo
		if err := json.Unmarshal(*raw, &page); err != nil {
			return err
		}
		for _, r := range page {
			out = append(out, r.repo())
		}
		return nil
	})
	return out, err
}
