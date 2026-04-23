package session

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"golang.org/x/term"
)

type Prompter interface {
	PromptText(label string) (string, error)
	PromptPassword(label string) (string, error)
}

type TerminalPrompter struct {
	in  *os.File
	out *os.File
}

func NewTerminalPrompter() *TerminalPrompter {
	return &TerminalPrompter{
		in:  os.Stdin,
		out: os.Stdout,
	}
}

func (p *TerminalPrompter) PromptText(label string) (string, error) {
	if _, err := fmt.Fprint(p.out, label); err != nil {
		return "", err
	}

	reader := bufio.NewReader(p.in)
	value, err := reader.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(value), nil
}

func (p *TerminalPrompter) PromptPassword(label string) (string, error) {
	if _, err := fmt.Fprint(p.out, label); err != nil {
		return "", err
	}

	fd := int(p.in.Fd())
	if term.IsTerminal(fd) {
		value, err := term.ReadPassword(fd)
		fmt.Fprintln(p.out)
		if err == nil {
			return strings.TrimSpace(string(value)), nil
		}
	}

	return p.PromptText("")
}
