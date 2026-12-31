package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"

	"github.com/lukebrown14-code/rolecall/internal/config"
)

func approveEditorCommand(args []string) error {
	if len(args) != 0 {
		return errors.New("usage: rolecall approve-editor")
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
	if _, err := fmt.Fprintf(os.Stdout, "Editor command (escaped):\n%s\nAllow Rolecall to run this command until it changes? Type yes to approve [no]: ", config.EditorPrompt(editor)); err != nil {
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
