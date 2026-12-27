package vcs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	httpnode "github.com/neul-labs/m9m/internal/nodes/http"
)

// defaultGitHubBaseURL is the API used unless baseUrl or the credential's server
// points to a GitHub Enterprise instance.
const defaultGitHubBaseURL = "https://api.github.com"

// GitHubNode provides GitHub API integration
type GitHubNode struct {
	*base.BaseNode
	httpClient *http.Client
}

// NewGitHubNode creates a new GitHub node
func NewGitHubNode() *GitHubNode {
	return &GitHubNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        "GitHub",
			Description: "Interact with GitHub API for repositories, issues, pull requests, and more",
			Category:    "vcs",
		}),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Execute runs the GitHub node
func (n *GitHubNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	resource, _ := nodeParams["resource"].(string)
	if resource == "" {
		resource = "repository"
	}

	operation, _ := nodeParams["operation"].(string)
	if operation == "" {
		operation = "get"
	}

	// Get authentication token
	token := n.getToken(nodeParams)
	if token == "" {
		return nil, fmt.Errorf("GitHub token is required")
	}

	baseURL := n.getBaseURL(nodeParams)

	// SECURITY: a workflow can choose the host, so it follows the same rules as the
	// HTTP Request node
	if baseURL != defaultGitHubBaseURL {
		if n.GetBoolParameter(nodeParams, "allowInternalRequests", false) {
			log.Printf("SECURITY WARNING: SSRF protection disabled for GitHub API at %s", baseURL)
		} else if err := httpnode.ValidateURLForSSRF(baseURL); err != nil {
			return nil, n.CreateError(fmt.Sprintf("SSRF protection: %v", err), nil)
		}
	}

	var results []model.DataItem

	for _, item := range inputData {
		var result interface{}
		var err error

		switch resource {
		case "repository":
			result, err = n.handleRepositoryOperation(operation, baseURL, token, nodeParams, item)
		case "issue":
			result, err = n.handleIssueOperation(operation, baseURL, token, nodeParams, item)
		case "pullRequest":
			result, err = n.handlePullRequestOperation(operation, baseURL, token, nodeParams, item)
		case "user":
			result, err = n.handleUserOperation(operation, baseURL, token, nodeParams, item)
		default:
			return nil, fmt.Errorf("unsupported resource: %s", resource)
		}

		if err != nil {
			return nil, err
		}

		items, err := toDataItems(result)
		if err != nil {
			return nil, err
		}
		results = append(results, items...)
	}

	return results, nil
}

// toDataItems turns a decoded API response into items: one per element of a list,
// or a single one for an object.
func toDataItems(result interface{}) ([]model.DataItem, error) {
	list, isList := result.([]interface{})
	if !isList {
		list = []interface{}{result}
	}

	items := make([]model.DataItem, 0, len(list))
	for _, element := range list {
		object, ok := element.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("unexpected GitHub API response: expected an object, got %T", element)
		}
		items = append(items, model.DataItem{JSON: object})
	}
	return items, nil
}

// getBaseURL returns the API base URL: the baseUrl parameter, the server field of
// n8n's githubApi credential, or the public API.
func (n *GitHubNode) getBaseURL(nodeParams map[string]interface{}) string {
	candidates := []interface{}{nodeParams["baseUrl"], nodeParams["server"]}
	if creds, ok := nodeParams["credentials"].(map[string]interface{}); ok {
		candidates = append(candidates, creds["server"])
	}
	for _, candidate := range candidates {
		if value, ok := candidate.(string); ok && strings.TrimSpace(value) != "" {
			return strings.TrimRight(strings.TrimSpace(value), "/")
		}
	}
	return defaultGitHubBaseURL
}

func (n *GitHubNode) getToken(nodeParams map[string]interface{}) string {
	if creds, ok := nodeParams["credentials"].(map[string]interface{}); ok {
		if token, ok := creds["accessToken"].(string); ok {
			return token
		}
	}
	return ""
}

func (n *GitHubNode) handleRepositoryOperation(operation, baseURL, token string, nodeParams map[string]interface{}, item model.DataItem) (interface{}, error) {
	owner, _ := nodeParams["owner"].(string)
	repo, _ := nodeParams["repository"].(string)

	if owner == "" || repo == "" {
		if o, ok := item.JSON["owner"].(string); ok {
			owner = o
		}
		if r, ok := item.JSON["repository"].(string); ok {
			repo = r
		}
	}

	switch operation {
	case "get":
		return n.makeAPIRequest("GET", baseURL, fmt.Sprintf("/repos/%s/%s", owner, repo), token, nil)
	case "list":
		return n.makeAPIRequest("GET", baseURL, fmt.Sprintf("/users/%s/repos", owner), token, nil)
	default:
		return nil, fmt.Errorf("unsupported repository operation: %s", operation)
	}
}

func (n *GitHubNode) handleIssueOperation(operation, baseURL, token string, nodeParams map[string]interface{}, item model.DataItem) (interface{}, error) {
	owner, _ := nodeParams["owner"].(string)
	repo, _ := nodeParams["repository"].(string)

	switch operation {
	case "list":
		return n.makeAPIRequest("GET", baseURL, fmt.Sprintf("/repos/%s/%s/issues", owner, repo), token, nil)
	case "get":
		issueNumber, _ := nodeParams["issueNumber"].(float64)
		return n.makeAPIRequest("GET", baseURL, fmt.Sprintf("/repos/%s/%s/issues/%d", owner, repo, int(issueNumber)), token, nil)
	default:
		return nil, fmt.Errorf("unsupported issue operation: %s", operation)
	}
}

func (n *GitHubNode) handlePullRequestOperation(operation, baseURL, token string, nodeParams map[string]interface{}, item model.DataItem) (interface{}, error) {
	owner, _ := nodeParams["owner"].(string)
	repo, _ := nodeParams["repository"].(string)

	switch operation {
	case "list":
		return n.makeAPIRequest("GET", baseURL, fmt.Sprintf("/repos/%s/%s/pulls", owner, repo), token, nil)
	case "get":
		prNumber, _ := nodeParams["pullNumber"].(float64)
		return n.makeAPIRequest("GET", baseURL, fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, int(prNumber)), token, nil)
	default:
		return nil, fmt.Errorf("unsupported pull request operation: %s", operation)
	}
}

func (n *GitHubNode) handleUserOperation(operation, baseURL, token string, nodeParams map[string]interface{}, item model.DataItem) (interface{}, error) {
	switch operation {
	case "getAuthenticated":
		return n.makeAPIRequest("GET", baseURL, "/user", token, nil)
	case "get":
		username, _ := nodeParams["username"].(string)
		return n.makeAPIRequest("GET", baseURL, fmt.Sprintf("/users/%s", username), token, nil)
	default:
		return nil, fmt.Errorf("unsupported user operation: %s", operation)
	}
}

func (n *GitHubNode) makeAPIRequest(method, baseURL, path, token string, body interface{}) (interface{}, error) {
	url := baseURL + path

	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "m9m")

	resp, err := n.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		var errorResp map[string]interface{}
		_ = json.NewDecoder(resp.Body).Decode(&errorResp)
		return nil, fmt.Errorf("GitHub API error (%d): %v", resp.StatusCode, errorResp)
	}

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read GitHub API response: %w", err)
	}
	// Calls that return nothing, such as a 204, have no body to decode
	if len(bytes.TrimSpace(data)) == 0 {
		return map[string]interface{}{"success": true}, nil
	}

	var result interface{}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("GitHub API returned a response that is not JSON (%d): %w", resp.StatusCode, err)
	}

	return result, nil
}
