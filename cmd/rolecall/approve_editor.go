package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

// approveEditorCommand is `rolecall approve-editor`: the Owner approves the Editor command in
// effect from a terminal, for browser mode, which has no native message. It reads the answer
// only from a terminal, so no other program's output can give it.
func approveEditorCommand(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: rolecall approve-editor")
	}
	if !terminalInput(os.Stdin.Fd()) {
		return errors.New("Run rolecall approve-editor in a terminal, such as PowerShell or Command Prompt on Windows, without redirecting input")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	cfg, err := config.Load(home, "")
	var broken *config.FileError
	// Match the fallback used when opening a broken config.toml for repair.
	if err != nil && !errors.Is(err, config.ErrNoWorkspace) && !errors.As(err, &broken) {
		return err
	}
	editor := config.ResolveEditor(cfg.Editor)
	if err := config.CheckEditor(editor); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(os.Stdout, "Editor command from %s (escaped)\n%s\nApprove only if you recognise this command and chose it yourself. If not, press Enter and change the Editor in Settings.\nIt must also match the command in the app, which can have different settings.\nType yes to approve [no]: ", cfg.EditorSource, config.EditorPrompt(editor)); err != nil {
		return err
	}
	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() || input.Text() != "yes" {
		fmt.Println("Editor approval unchanged.")
		return input.Err()
	}
	if err := config.ApproveEditor(config.Path(home), editor); err != nil {
		return fmt.Errorf("could not save Editor approval: %w", err)
	}
	fmt.Println("Editor approved.")
	return nil
}
