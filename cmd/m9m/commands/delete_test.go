package commands

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/service"
)

type fakeDeleter struct {
	deleted []string
}

func (f *fakeDeleter) GetWorkflow(_, idOrName string) (*service.Response, error) {
	if idOrName != "wf_1" && idOrName != "Old Workflow" {
		return &service.Response{Error: "workflow not found: " + idOrName}, nil
	}
	return &service.Response{Success: true, Data: map[string]interface{}{"id": "wf_1", "name": "Old Workflow"}}, nil
}

func (f *fakeDeleter) DeleteWorkflow(_, id string) (*service.Response, error) {
	f.deleted = append(f.deleted, id)
	return &service.Response{Success: true}, nil
}

func TestConfirmDelete(t *testing.T) {
	answers := map[string]bool{
		"y\n": true, "Y\n": true, "yes\r\n": true, " y \n": true, "y": true,
		"\n": false, "n\n": false, "no\n": false, "yep\n": false,
	}
	for answer, want := range answers {
		var prompt bytes.Buffer
		got, err := confirmDelete(strings.NewReader(answer), &prompt, "Old Workflow", "wf_1")
		require.NoError(t, err, "%q", answer)
		assert.Equal(t, want, got, "%q", answer)
		assert.Equal(t, "Delete workflow 'Old Workflow' (wf_1)? [y/N] ", prompt.String())
	}

	_, err := confirmDelete(strings.NewReader(""), &bytes.Buffer{}, "Old Workflow", "wf_1")
	assert.ErrorIs(t, err, errNeedsForce)
}

func TestDeleteWorkflow(t *testing.T) {
	tests := []struct {
		name     string
		workflow string
		options  deleteOptions
		answer   string
		deleted  []string
		out      string
		err      string
	}{
		{
			name: "confirmed by name", workflow: "Old Workflow",
			options: deleteOptions{interactive: true}, answer: "y\n",
			deleted: []string{"wf_1"}, out: "Deleted workflow 'Old Workflow' (wf_1)\n",
		},
		{
			name: "declined", workflow: "wf_1",
			options: deleteOptions{interactive: true}, answer: "\n",
		},
		{
			name: "forced with JSON output", workflow: "Old Workflow",
			options: deleteOptions{force: true, json: true},
			deleted: []string{"wf_1"}, out: "{\"deleted\":\"wf_1\"}\n",
		},
		{
			name: "no terminal", workflow: "wf_1", answer: "y\n",
			err: "--force",
		},
		{
			name: "unknown workflow", workflow: "missing",
			options: deleteOptions{force: true},
			err:     "workflow not found: missing",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := &fakeDeleter{}
			var out, prompt bytes.Buffer
			err := deleteWorkflow(client, tt.workflow, tt.options, strings.NewReader(tt.answer), &out, &prompt)
			if tt.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tt.err)
			}
			assert.Equal(t, tt.deleted, client.deleted)
			assert.Equal(t, tt.out, out.String())
		})
	}
}

type failingDeleter struct{ fakeDeleter }

func (f *failingDeleter) DeleteWorkflow(string, string) (*service.Response, error) {
	return nil, errors.New("connection lost")
}

func TestDeleteWorkflowReportsFailure(t *testing.T) {
	var out bytes.Buffer
	err := deleteWorkflow(&failingDeleter{}, "wf_1", deleteOptions{force: true}, strings.NewReader(""), &out, &bytes.Buffer{})
	assert.EqualError(t, err, "connection lost")
	assert.Empty(t, out.String())
}
