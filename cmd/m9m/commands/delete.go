package commands

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neul-labs/m9m/internal/service"
)

var deleteForce bool

var deleteCmd = &cobra.Command{
	Use:   "delete <workflow>",
	Short: "Delete a workflow",
	Long: `Delete a workflow by ID or name. Asks for confirmation first.

Examples:
  m9m delete workflow-id
  m9m delete "Old Workflow"
  m9m delete "Old Workflow" --force
  m9m delete workflow-id --force --output json`,
	Args: cobra.ExactArgs(1),
	Run:  runDelete,
}

func init() {
	deleteCmd.Flags().BoolVar(&deleteForce, "force", false, "Skip confirmation")
}

var errNeedsForce = errors.New("cannot ask for confirmation without a terminal, use --force to delete without asking")

// workflowDeleter is the part of the service client that this command needs.
type workflowDeleter interface {
	GetWorkflow(workspace, idOrName string) (*service.Response, error)
	DeleteWorkflow(workspace, id string) (*service.Response, error)
}

type deleteOptions struct {
	workspace   string
	force       bool
	json        bool
	interactive bool // stdin is a terminal
}

func runDelete(cmd *cobra.Command, args []string) {
	options := deleteOptions{
		workspace:   workspaceFlag,
		force:       deleteForce,
		json:        outputFlag == "json",
		interactive: isTerminal(os.Stdin),
	}
	if err := deleteWorkflow(service.NewClient(nil), args[0], options, os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

// deleteWorkflow asks on prompt, so that out has only the result.
func deleteWorkflow(client workflowDeleter, idOrName string, options deleteOptions, in io.Reader, out, prompt io.Writer) error {
	resp, err := client.GetWorkflow(options.workspace, idOrName)
	if err != nil {
		return err
	}
	if !resp.Success {
		return errors.New(resp.Error)
	}
	workflow, _ := resp.Data.(map[string]interface{})
	id, _ := workflow["id"].(string)
	name, _ := workflow["name"].(string)
	if id == "" {
		return errors.New("invalid response format")
	}

	if !options.force {
		if !options.interactive {
			return errNeedsForce
		}
		confirmed, err := confirmDelete(in, prompt, name, id)
		if err != nil {
			return err
		}
		if !confirmed {
			fmt.Fprintln(prompt, "Nothing was deleted.")
			return nil
		}
	}

	resp, err = client.DeleteWorkflow(options.workspace, id)
	if err != nil {
		return err
	}
	if !resp.Success {
		return errors.New(resp.Error)
	}

	if options.json {
		return json.NewEncoder(out).Encode(map[string]string{"deleted": id})
	}
	fmt.Fprintf(out, "Deleted workflow '%s' (%s)\n", name, id)
	return nil
}

// confirmDelete returns true only for a clear yes.
func confirmDelete(in io.Reader, prompt io.Writer, name, id string) (bool, error) {
	fmt.Fprintf(prompt, "Delete workflow '%s' (%s)? [y/N] ", name, id)
	answer, err := bufio.NewReader(in).ReadString('\n')
	if errors.Is(err, io.EOF) && answer == "" {
		fmt.Fprintln(prompt)
		return false, errNeedsForce
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("cannot read the answer: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}

// isTerminal is also true for the null device. Reading that ends at once, and
// confirmDelete treats this like a missing terminal.
func isTerminal(file *os.File) bool {
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
