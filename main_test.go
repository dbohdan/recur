// Copyright (c) 2023-2026 D. Bohdan
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	commandCat    = "test/cat/cat"
	commandEnv    = "test/env/env"
	commandExit99 = "test/exit99/exit99"
	commandHello  = "test/hello/hello"
	commandRecur  = "./recur"
	commandSleep  = "test/sleep/sleep"
	noSuchCommand = "no-such-command-should-exist"
)

func runCommand(args ...string) (string, string, error) {
	cmd := exec.Command(commandRecur, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()

	return stdout.String(), stderr.String(), err
}

func runCommandWithStdin(stdin string, args ...string) (string, string, error) {
	cmd := exec.Command(commandRecur, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Stdin = strings.NewReader(stdin)
	err := cmd.Run()

	return stdout.String(), stderr.String(), err
}

func TestUsage(t *testing.T) {
	_, stderr, _ := runCommand()

	if matched, _ := regexp.MatchString("<command>", stderr); !matched {
		t.Error("Expected '<command>' in stderr")
	}
}

func TestEmptyCommand(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		_, stderr, err := runCommand("")

		if matched, _ := regexp.MatchString(`<command> must not be empty`, stderr); !matched {
			t.Errorf("Expected '<command> must not be empty' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("after options", func(t *testing.T) {
		_, stderr, err := runCommand("-a", "1", "")

		if matched, _ := regexp.MatchString(`<command> must not be empty`, stderr); !matched {
			t.Errorf("Expected '<command> must not be empty' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})
}

func TestVersion(t *testing.T) {
	stdout, _, _ := runCommand("--version")

	if matched, _ := regexp.MatchString(`\d+\.\d+\.\d+`, stdout); !matched {
		t.Error("Expected version format in stdout")
	}
}

func TestGroupedShortFlags(t *testing.T) {
	t.Run("-uv equals -u -v", func(t *testing.T) {
		stdout, _, err := runCommand("-uv", "--condition", "attempt == 5", commandHello)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		if count := len(regexp.MustCompile("hello").FindAllString(stdout, -1)); count != 5 {
			t.Errorf("Expected 5 instances of 'hello', got %d", count)
		}
	})

	t.Run("-uFv with negative delay value", func(t *testing.T) {
		_, stderr, _ := runCommand("-uFv", "-d", "-33.99s", "-a", "2", commandExit99)

		if count := len(regexp.MustCompile("command exited with code 99").FindAllString(stderr, -1)); count != 2 {
			t.Errorf("Expected 2 instances of 'command exited with code 99', got %d", count)
		}
	})

	t.Run("-vv counts as two verbose options", func(t *testing.T) {
		_, stderr, _ := runCommand("-vv", "-a", "2", "-c", "False", commandHello)

		// Level 2 logs condition details; level 1 does not.
		if count := len(regexp.MustCompile("condition not met").FindAllString(stderr, -1)); count != 2 {
			t.Errorf("Expected 2 instances of 'condition not met', got %d", count)
		}
	})

	t.Run("-vvvvvv is too many", func(t *testing.T) {
		_, stderr, err := runCommand("-vvvvvv", "")

		if matched, _ := regexp.MatchString("Error:.*?verbose options", stderr); !matched {
			t.Error("Expected 'Error:.*?verbose options' in stderr")
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("-Ef is not -EF", func(t *testing.T) {
		// -Ef: hold stderr and retry forever until attempt 2.
		stdout, _, err := runCommand("-Ef", "-c", "attempt == 2", commandHello)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		if count := strings.Count(stdout, "hello"); count != 2 {
			t.Errorf("Expected 2 instances of 'hello', got %d", count)
		}
	})

	t.Run("value option last in group", func(t *testing.T) {
		stdout, _, err := runCommand("-uvd", "1s", "-c", "attempt == 2", commandHello)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		if count := strings.Count(stdout, "hello"); count != 2 {
			t.Errorf("Expected 2 instances of 'hello', got %d", count)
		}
	})

	t.Run("glued value in group", func(t *testing.T) {
		_, stderr, err := runCommand("-uvd1s", commandHello)

		if matched, _ := regexp.MatchString("invalid option: -d in -uvd1s takes a value", stderr); !matched {
			t.Errorf("Expected 'invalid option' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("glued value after single option", func(t *testing.T) {
		_, stderr, err := runCommand("-a5", commandHello)

		if matched, _ := regexp.MatchString("invalid option: -a in -a5 takes a value", stderr); !matched {
			t.Errorf("Expected 'invalid option' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("unknown letter in group", func(t *testing.T) {
		_, stderr, err := runCommand("-uX", commandHello)

		if matched, _ := regexp.MatchString("unknown option: -X in -uX", stderr); !matched {
			t.Errorf("Expected 'unknown option: -X in -uX' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("uppercase letter mistaken for lowercase in group", func(t *testing.T) {
		_, stderr, err := runCommand("-FM", commandHello)

		if matched, _ := regexp.MatchString("unknown option: -M in -FM", stderr); !matched {
			t.Errorf("Expected 'unknown option: -M in -FM' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("not expanded after --", func(t *testing.T) {
		_, _, err := runCommand("--", "-uv")

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeCommandNotFound {
			t.Errorf("Expected exit status 127 for command '-uv', got %v", err)
		}
	})

	t.Run("negative values still accepted", func(t *testing.T) {
		stdout, _, err := runCommand("-a", "-1", "-c", "attempt == 2", "-d", "-1s", commandHello)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}

		if count := strings.Count(stdout, "hello"); count != 2 {
			t.Errorf("Expected 2 instances of 'hello', got %d", count)
		}
	})
}

// expectHelpOrVersion runs recur and checks that it prints the help message or the version and exits with status 0.
func expectHelpOrVersion(t *testing.T, wantVersion bool, args ...string) {
	t.Helper()

	stdout, stderr, err := runCommand(args...)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	output := stdout + stderr
	if wantVersion {
		if matched, _ := regexp.MatchString(`^\d+\.\d+\.\d+\n$`, stdout); !matched {
			t.Errorf("Expected version in stdout, got %q", stdout)
		}

		return
	}

	if !strings.Contains(output, "Usage: ") || !strings.Contains(output, "Options:") {
		t.Errorf("Expected help message, got stdout %q, stderr %q", stdout, stderr)
	}
}

// TestHelpShortCircuits checks that requesting help wins over usage error in recur's options.
func TestHelpShortCircuits(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		expectHelpOrVersion(t, false, "-h")
	})

	t.Run("after unknown long option", func(t *testing.T) {
		expectHelpOrVersion(t, false, "--foo", "--help", commandExit99)
	})

	t.Run("before unknown long option", func(t *testing.T) {
		expectHelpOrVersion(t, false, "--help", "--foo", commandExit99)
	})

	t.Run("after unknown group", func(t *testing.T) {
		expectHelpOrVersion(t, false, "--wrong", "-uXh", commandExit99)
	})

	t.Run("in group with unknown letter", func(t *testing.T) {
		expectHelpOrVersion(t, false, "-uXh", commandExit99)
	})

	t.Run("after too many verbose options", func(t *testing.T) {
		expectHelpOrVersion(t, false, "-vvvvvv", "-h", "")
	})

	t.Run("after mutually exclusive conditions", func(t *testing.T) {
		expectHelpOrVersion(t, false, "-c", "True", "-C", "cond.star", "-h", commandExit99)
	})

	t.Run("after options that take value", func(t *testing.T) {
		expectHelpOrVersion(t, false, "-c", "False", "-a", "5", "-h", commandExit99)
	})

	t.Run("before version in group", func(t *testing.T) {
		expectHelpOrVersion(t, false, "-hV")
	})
}

// TestHelpDoesNotShortCircuit checks that "-h" is not treated as a request for help when it is the value of an option or belongs to the command.
func TestHelpDoesNotShortCircuit(t *testing.T) {
	t.Run("value of -c", func(t *testing.T) {
		_, stderr, err := runCommand("-c", "-h", commandHello)
		if matched, _ := regexp.MatchString("undefined: h", stderr); !matched {
			t.Errorf("Expected 'undefined: h' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			t.Errorf("Expected exit status 1, got %v", err)
		}
	})

	t.Run("value of -a", func(t *testing.T) {
		_, stderr, err := runCommand("-a", "-h", commandHello)
		if matched, _ := regexp.MatchString("invalid maximum number of attempts: -h", stderr); !matched {
			t.Errorf("Expected 'invalid maximum number of attempts: -h' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("value of -c at end of group", func(t *testing.T) {
		_, stderr, err := runCommand("-uc", "-h", commandHello)
		if matched, _ := regexp.MatchString("undefined: h", stderr); !matched {
			t.Errorf("Expected 'undefined: h' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			t.Errorf("Expected exit status 1, got %v", err)
		}
	})

	t.Run("after --", func(t *testing.T) {
		_, stderr, err := runCommand("--", "-h")
		if matched, _ := regexp.MatchString("maximum 10 attempts reached", stderr); !matched {
			t.Errorf("Expected 'maximum 10 attempts reached' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeCommandNotFound {
			t.Errorf("Expected exit status 127, got %v", err)
		}
	})

	t.Run("argument of the command", func(t *testing.T) {
		stdout, stderr, err := runCommand(commandHello, "-h")
		if matched, _ := regexp.MatchString("print message to stderr", stdout+stderr); !matched {
			t.Errorf("Expected the command's own help in output, got stdout %q, stderr %q", stdout, stderr)
		}

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})
}

func TestVersionShortCircuits(t *testing.T) {
	t.Run("alone", func(t *testing.T) {
		expectHelpOrVersion(t, true, "-V")
	})

	t.Run("after unknown long option", func(t *testing.T) {
		expectHelpOrVersion(t, true, "--wrong", "-V")
	})

	t.Run("in group before help", func(t *testing.T) {
		expectHelpOrVersion(t, true, "-Vh")
	})
}

func TestEcho(t *testing.T) {
	stdout, _, _ := runCommand(commandHello)

	if matched, _ := regexp.MatchString("hello", stdout); !matched {
		t.Error("Expected 'hello' in stdout")
	}
}

func TestEnv(t *testing.T) {
	_, _, err := runCommand(commandEnv)

	if _, ok := err.(*exec.ExitError); ok {
		t.Errorf("Expected exit status 0, got %v", err)
	}
}

func TestExitCode(t *testing.T) {
	_, _, err := runCommand(commandExit99)

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 99 {
		t.Errorf("Expected exit status 99, got %v", err)
	}
}

func TestCommandNotFound(t *testing.T) {
	_, _, err := runCommand(noSuchCommand)

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 127 {
		t.Errorf("Expected exit status 127, got %v", err)
	}
}

func TestOptions(t *testing.T) {
	_, _, err := runCommand("-a", "0", "-b", "1s", "-d", "0", "-F", "--jitter", "0,0.1s", "-m", "0", commandHello)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestEndOfOptions(t *testing.T) {
	_, _, err := runCommand("--", commandHello)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestEndOfOptionsHelp(t *testing.T) {
	_, _, err := runCommand("--", commandExit99, "--help")

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 99 {
		t.Errorf("Expected exit status 99, got %v", err)
	}
}

// TestDoubleDashIsNotAValue checks that "--" never serves as the value of an option.
// It only ends recur's options, so an option followed by "--" is reported as having no value rather than taking "--" or the next argument.
func TestDoubleDashIsNotAValue(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"short option", []string{"-a", "--", commandHello}},
		{"duration option", []string{"-d", "--", commandHello}},
		{"condition", []string{"-c", "--", commandHello}},
		{"condition file", []string{"-C", "--", commandHello}},
		{"report", []string{"-R", "--", commandHello}},
		{"long option", []string{"--delay", "--", commandHello}},
		{"end of group", []string{"-ua", "--", commandHello}},
		{"before -h", []string{"-a", "--", "-h"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, err := runCommand(tc.args...)

			if matched, _ := regexp.MatchString(`no value for option`, stderr); !matched {
				t.Errorf("Expected 'no value for option' in stderr, got %q", stderr)
			}

			if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
				t.Errorf("Expected exit status 2, got %v", err)
			}
		})
	}

	t.Run("-- still ends options and can be the command", func(t *testing.T) {
		// The first "--" ends recur's options; the second is the command.
		// It is (normally) not found, which is a retryable failure: recur runs out of attempts and exits 127
		// (instead of treating the second "--" as a delimiter or an option value).
		_, stderr, err := runCommand("--", "--")

		if matched, _ := regexp.MatchString("maximum 10 attempts reached", stderr); !matched {
			t.Errorf("Expected 'maximum 10 attempts reached' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeCommandNotFound {
			t.Errorf("Expected exit status 127, got %v", err)
		}
	})

	t.Run("-R -- does not create a file named --", func(t *testing.T) {
		// Run recur from a scratch directory by absolute path so that any file it creates lands there and can be checked for.
		recurPath, err := filepath.Abs(commandRecur)
		if err != nil {
			t.Fatalf("Failed to resolve recur path: %v", err)
		}

		workDir, err := os.Getwd()
		if err != nil {
			t.Fatalf("Failed to get working directory: %v", err)
		}

		tempDir := t.TempDir()
		if err := os.Chdir(tempDir); err != nil {
			t.Fatalf("Failed to change directory: %v", err)
		}

		defer func() {
			_ = os.Chdir(workDir)
		}()

		cmd := exec.Command(recurPath, "-R", "--", filepath.Join(workDir, commandHello))
		_ = cmd.Run()

		if _, statErr := os.Stat("--"); !os.IsNotExist(statErr) {
			t.Errorf("Expected no file named '--', stat error: %v", statErr)
		}
	})
}

func TestAttemptsTrailingGarbageOptions(t *testing.T) {
	_, _, err := runCommand("-a", "0abcdef", commandHello)

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
		t.Errorf("Expected exit status 2, got %v", err)
	}
}

func TestBackoffAndNegativeDelay(t *testing.T) {
	_, stderr, _ := runCommand("-a", "2", "-b", "1.05s", "-d", "-1s", "-v", commandExit99)

	if matched, _ := regexp.MatchString(`waiting \d{2}ms`, stderr); !matched {
		t.Error(`Expected 'waiting \d{2}ms' in stderr`)
	}
}

func TestFibonacciBackoff(t *testing.T) {
	_, stderr, _ := runCommand("-d", "-33.99s", "-F", "-v", commandExit99)

	if matched, _ := regexp.MatchString(`waiting 10ms after attempt 9\n`, stderr); !matched {
		t.Error(`Expected 'waiting 10ms after attempt 9\n' in stderr`)
	}
}

func TestVerbose(t *testing.T) {
	_, stderr, _ := runCommand("-v", "-a", "3", commandExit99)

	if count := len(regexp.MustCompile("command exited with code").FindAllString(stderr, -1)); count != 3 {
		t.Errorf("Expected 3 instances of 'command exited with code', got %d", count)
	}

	if !strings.Contains(stderr, "on attempt 3\n") {
		t.Error("Expected 'on attempt 3' in stderr")
	}
}

func TestVerboseDateTime(t *testing.T) {
	_, stderr, _ := runCommand("-T", "-v", "-a", "2", commandExit99)

	if matched, _ := regexp.MatchString(`recur \[\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}[+Z]`, stderr); !matched {
		t.Error("Expected RFC 3339 date-time format in stderr")
	}

	if matched, _ := regexp.MatchString(`recur \[\d{2}:\d{2}:\d{2}\.\d\]: `, stderr); matched {
		t.Error("Did not expect elapsed time format in stderr")
	}
}

func TestVerboseCommandNotFound(t *testing.T) {
	_, stderr, _ := runCommand("-v", "-a", "3", noSuchCommand)

	if count := len(regexp.MustCompile("command was not found").FindAllString(stderr, -1)); count != 3 {
		t.Errorf("Expected 3 instances of 'command was not found', got %d", count)
	}
}

func TestVerboseConfig(t *testing.T) {
	_, stderr, _ := runCommand("-vv", "--verbose", commandHello)

	if matched, _ := regexp.MatchString(`main\.retryConfig{\n`, stderr); !matched {
		t.Error(`Expected 'main\.retryConfig{\n' in stderr`)
	}
}

func TestVerboseConfigWithZeros(t *testing.T) {
	_, stderr, _ := runCommand("-vv", "-vv", commandHello)

	if matched, _ := regexp.MatchString(`RandomSeed: 0`, stderr); !matched {
		t.Error(`Expected 'RandomSeed: 0' in stderr`)
	}
}

func TestVerboseTooMany(t *testing.T) {
	_, stderr, _ := runCommand("-vvvvvv", "")

	if matched, _ := regexp.MatchString("Error:.*?verbose options", stderr); !matched {
		t.Error("Expected 'Error:.*?verbose options' in stderr")
	}
}

func TestStopOnSuccess(t *testing.T) {
	stdout, _, _ := runCommand(commandHello)

	if count := len(regexp.MustCompile("hello").FindAllString(stdout, -1)); count != 1 {
		t.Errorf("Expected 1 instance of 'hello', got %d", count)
	}
}

func TestConditionTruthy(t *testing.T) {
	_, _, err := runCommand("--condition", "'a string'", commandHello)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestConditionFalsy(t *testing.T) {
	_, stderr, err := runCommand("-a", "2", "--condition", `""`, commandExit99)

	if err == nil {
		t.Error("Expected an error, got nil")
	}

	if matched, _ := regexp.MatchString("maximum 2 attempts reached", stderr); !matched {
		t.Error("Expected 'maximum 2 attempts reached' in stderr")
	}
}

// TestConditionEmpty checks that an expression with nothing in it is a usage error and reported before the command runs
// (rather than an evaluation failure after the first attempt has already executed).
func TestConditionEmpty(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"spaces", "   "},
		{"tabs and newlines", "\t\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "ran")

			args := []string{"-c", tc.value, "sh", "-c", "touch " + marker}
			_, stderr, err := runCommand(args...)

			if matched, _ := regexp.MatchString(`--condition must not be empty`, stderr); !matched {
				t.Errorf("Expected '--condition must not be empty' in stderr, got %q", stderr)
			}

			if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
				t.Errorf("Expected exit status 2, got %v", err)
			}

			if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
				t.Errorf("Command ran despite the empty condition (stat error: %v)", statErr)
			}
		})
	}

	t.Run("end of group", func(t *testing.T) {
		_, stderr, err := runCommand("-uc", "", commandHello)

		if matched, _ := regexp.MatchString(`--condition must not be empty`, stderr); !matched {
			t.Errorf("Expected '--condition must not be empty' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
			t.Errorf("Expected exit status 2, got %v", err)
		}
	})

	t.Run("empty string literal is a valid condition", func(t *testing.T) {
		// `""` is an expression that evaluates to an empty string, which is falsy.
		// Te command runs and the attempts are exhausted.
		_, stderr, _ := runCommand("-a", "2", "-c", `""`, commandExit99)

		if matched, _ := regexp.MatchString("maximum 2 attempts reached", stderr); !matched {
			t.Errorf("Expected 'maximum 2 attempts reached' in stderr, got %q", stderr)
		}
	})
}

// TestConditionSyntaxError checks that a condition that does not parse is a usage error reported before the command runs.
func TestConditionSyntaxError(t *testing.T) {
	for _, tc := range []struct {
		name string
		expr string
		want string
	}{
		{"statement", "pass", "got pass, want primary expression"},
		{"assignment", "code = 0", "got '=' after expression, want EOF"},
		{"dangling operator", "code ==", "got end of file, want primary expression"},
		{"unbalanced paren", "(", "got end of file, want primary expression"},
		{"is", "code is None", "got is after expression, want EOF"},
		{"set literal", "code in {1, 2}", "got ','"},
		{"function definition", "def main():\n    return True", "got def, want primary expression"},
		{"if statement", "if code == 0:\n    True", "got if, want primary expression"},
		{"unterminated string", "'code", "unexpected EOF in string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "ran")

			args := []string{"-c", tc.expr, "sh", "-c", "touch " + marker}
			_, stderr, err := runCommand(args...)

			if matched, _ := regexp.MatchString(regexp.QuoteMeta(tc.want), stderr); !matched {
				t.Errorf("Expected %q in stderr, got %q", tc.want, stderr)
			}

			if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != exitCodeBadUsage {
				t.Errorf("Expected exit status 2, got %v", err)
			}

			if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
				t.Errorf("Command ran despite the invalid condition (stat error: %v)", statErr)
			}
		})
	}

	// Errors that depend on the values the first attempt produces are left to the evaluator.
	t.Run("name error is left to the evaluator", func(t *testing.T) {
		_, stderr, err := runCommand("-c", "undefined_name", commandHello)

		if matched, _ := regexp.MatchString("condition evaluation failed: :1:1: undefined: undefined_name", stderr); !matched {
			t.Errorf("Expected 'undefined: undefined_name' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			t.Errorf("Expected exit status 1, got %v", err)
		}
	})

	t.Run("type error is left to the evaluator", func(t *testing.T) {
		_, stderr, err := runCommand("-c", `exit("foo")`, commandHello)

		if matched, _ := regexp.MatchString(`exit code wasn't 'int' or 'None'`, stderr); !matched {
			t.Errorf("Expected 'exit code wasn't' in stderr, got %q", stderr)
		}

		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
			t.Errorf("Expected exit status 1, got %v", err)
		}
	})
}

func TestConditionAttemptForever(t *testing.T) {
	t.Run("--forever", func(t *testing.T) {
		stdout, _, _ := runCommand("--condition", "attempt == 5", "--forever", commandHello)

		if count := len(regexp.MustCompile("hello").FindAllString(stdout, -1)); count != 5 {
			t.Errorf("Expected 5 instances of 'hello', got %d", count)
		}
	})

	t.Run("--unlimited", func(t *testing.T) {
		stdout, _, _ := runCommand("--condition", "attempt == 5", "--unlimited", commandHello)

		if count := len(regexp.MustCompile("hello").FindAllString(stdout, -1)); count != 5 {
			t.Errorf("Expected 5 instances of 'hello', got %d", count)
		}
	})
}

func TestConditionAttemptNegative(t *testing.T) {
	stdout, _, _ := runCommand("--attempts", "-1", "--condition", "attempt == 5", commandHello)

	if count := len(regexp.MustCompile("hello").FindAllString(stdout, -1)); count != 5 {
		t.Errorf("Expected 5 instances of 'hello', got %d", count)
	}
}

func TestConditionExitIfCode(t *testing.T) {
	_, _, err := runCommand("--condition", "exit(0) if code == 99 else False", commandExit99)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestConditionExitArgNone(t *testing.T) {
	_, _, err := runCommand("-c", "exit(None)", commandHello)

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 127 {
		t.Errorf("Expected exit status 127, got %v", err)
	}
}

func TestConditionExitArgTooLarge(t *testing.T) {
	_, stderr, err := runCommand("--condition", "exit(10000000000000000000)", commandHello)

	if matched, _ := regexp.MatchString("code too large", stderr); !matched {
		t.Error("Expected 'code too large' in stderr")
	}

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
		t.Errorf("Expected exit status 1, got %v", err)
	}
}

func TestConditionExitArgWrongType(t *testing.T) {
	_, stderr, err := runCommand("--condition", "exit('foo')", commandHello)

	if matched, _ := regexp.MatchString("exit code wasn't", stderr); !matched {
		t.Error("Expected \"exit code wasn't\" in stderr")
	}

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 1 {
		t.Errorf("Expected exit status 1, got %v", err)
	}
}

func TestConditionInspect(t *testing.T) {
	_, stderr, err := runCommand("--condition", "inspect(code) == 99 and exit(0)", commandExit99)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if matched, _ := regexp.MatchString("inspect: 99", stderr); !matched {
		t.Error("Expected 'inspect: 99' in stderr")
	}
}

func TestConditionInspectWithPrefix(t *testing.T) {
	_, stderr, err := runCommand("--condition", "inspect(code, prefix='code = ') == 99 and exit(0)", commandExit99)

	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if matched, _ := regexp.MatchString("code = 99", stderr); !matched {
		t.Error("Expected 'code = 99' in stderr")
	}
}

func TestConditionReSearchStdin(t *testing.T) {
	t.Run("simple match", func(t *testing.T) {
		_, _, err := runCommandWithStdin("hello world", "-I", "-c", `stdin.search("world")`, commandCat)

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("capture groups", func(t *testing.T) {
		_, _, err := runCommandWithStdin("hello world", "-I", "-c", `stdin.search("w(o)rld")[1] == "o"`, commandCat)

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("group and default", func(t *testing.T) {
		_, _, err := runCommandWithStdin(
			"hello world",
			"-I",
			"-c",
			`stdin.search("w(o)rld", group=1) == "o" and stdin.search("foo", group=1, default="bar") == "bar"`,
			commandCat,
		)

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("without -I flag", func(t *testing.T) {
		_, stderr, err := runCommandWithStdin("hello world", "-c", `stdin.search("world")`, commandCat)

		if err == nil {
			t.Error("Expected an error, got nil")
		}

		if matched, _ := regexp.MatchString("has no .search field or method", stderr); !matched {
			t.Error("Expected 'has no .search field or method' in stderr")
		}
	})
}

func TestConditionReSearchStdout(t *testing.T) {
	t.Run("simple match", func(t *testing.T) {
		_, _, err := runCommand("-O", "-c", `stdout.search("hello")`, commandHello)

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("capture groups", func(t *testing.T) {
		_, _, err := runCommand("-O", "-c", `stdout.search("h(e)llo")[1] == "e"`, commandHello)

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("group and default", func(t *testing.T) {
		_, _, err := runCommand(
			"-O",
			"-c",
			`stdout.search("h(e)llo", group=1) == "e" and stdout.search("foo", group=1, default="bar") == "bar"`,
			commandHello,
		)

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("without -O flag", func(t *testing.T) {
		_, stderr, err := runCommand("-c", `stdout.search("hello")`, commandHello)

		if err == nil {
			t.Error("Expected an error, got nil")
		}

		if matched, _ := regexp.MatchString("has no .search field or method", stderr); !matched {
			t.Error("Expected 'has no .search field or method' in stderr")
		}
	})
}

func TestConditionReSearchStderr(t *testing.T) {
	t.Run("simple match", func(t *testing.T) {
		_, _, err := runCommand("-E", "-c", `stderr.search("hello")`, commandHello, "--stderr")

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("capture groups", func(t *testing.T) {
		_, _, err := runCommand("-E", "-c", `stderr.search("h(e)llo")[1] == "e"`, commandHello, "--stderr")

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("group and default", func(t *testing.T) {
		_, _, err := runCommand(
			"-E",
			"-c",
			`stderr.search("h(e)llo", group=1) == "e" and stderr.search("foo", group=1, default="bar") == "bar"`,
			commandHello, "--stderr",
		)

		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("without -E flag", func(t *testing.T) {
		_, stderr, err := runCommand("-c", `stderr.search("hello")`, commandHello, "--stderr")

		if err == nil {
			t.Error("Expected an error, got nil")
		}

		if matched, _ := regexp.MatchString("has no .search field or method", stderr); !matched {
			t.Error("Expected 'has no .search field or method' in stderr")
		}
	})
}

func TestConditionTimeAndTotalTime(t *testing.T) {
	stdout, _, _ := runCommand("--condition", "total_time > time", commandSleep, "0.1")

	if count := len(regexp.MustCompile("T").FindAllString(stdout, -1)); count != 2 {
		t.Errorf("Expected 2 instances of 'T', got %d", count)
	}
}

func TestReset(t *testing.T) {
	_, stderr, err := runCommand("--backoff", "0.1s", "--condition", "attempt == 3", "--reset", "10ms", "--verbose", commandSleep, "0.01")
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if count := len(regexp.MustCompile("waiting 100ms").FindAllString(stderr, -1)); count != 2 {
		t.Errorf("Expected 2 instances of 'waiting 100ms', got %d", count)
	}
}

func TestConditionTotalTime(t *testing.T) {
	stdout, _, _ := runCommand("--condition", "total_time > 0.3", commandSleep, "0.1")

	if matched, _ := regexp.MatchString(`(?:T\s*){2,3}`, stdout); !matched {
		t.Error(`Expected '(?:T\s*){2,3}' in stdout`)
	}
}

func TestConditionCommandNotFound(t *testing.T) {
	_, _, err := runCommand("--condition", "command_found or exit(42)", noSuchCommand)

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 42 {
		t.Errorf("Expected exit status 42, got %v", err)
	}
}

func TestConditionCommandNotFoundCode(t *testing.T) {
	_, _, err := runCommand("--condition", "code == None and exit(42)", noSuchCommand)

	if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 42 {
		t.Errorf("Expected exit status 42, got %v", err)
	}
}

func TestConditionTimeout(t *testing.T) {
	_, stderr, _ := runCommand("--attempts", "3", "--timeout", "100ms", "--verbose", commandSleep, "1")

	if count := len(regexp.MustCompile("command timed out").FindAllString(stderr, -1)); count != 3 {
		t.Errorf("Expected 3 instances of 'command timed out', got %d", count)
	}
}

func TestReplayStdin(t *testing.T) {
	t.Run("without stdin replay", func(t *testing.T) {
		stdout, _, _ := runCommandWithStdin("hi\n", "-a", "3", "-c", "False", commandCat)
		if count := strings.Count(stdout, "hi"); count != 1 {
			t.Errorf("Expected 1 instance of 'hi', got %d", count)
		}
	})

	t.Run("with stdin replay", func(t *testing.T) {
		stdout, _, _ := runCommandWithStdin("hi\n", "-a", "3", "-c", "False", "-I", commandCat)
		if count := strings.Count(stdout, "hi"); count != 3 {
			t.Errorf("Expected 3 instances of 'hi', got %d", count)
		}
	})
}

func TestHoldStdout(t *testing.T) {
	t.Run("no holding stdout", func(t *testing.T) {
		stdout, _, _ := runCommand("-a", "3", "-c", "False", commandHello)
		if count := strings.Count(stdout, "hello"); count != 3 {
			t.Errorf("Expected 3 instances of 'hello', got %d", count)
		}
	})

	t.Run("holding stdout, failure", func(t *testing.T) {
		stdout, _, _ := runCommand("-a", "3", "-c", "False", "-O", commandHello)
		if stdout != "" {
			t.Errorf("Expected empty stdout, got %q", stdout)
		}
	})

	t.Run("holding stdout, success", func(t *testing.T) {
		stdout, _, _ := runCommand("-a", "3", "-c", "attempt == 2", "-O", commandHello)
		if stdout != "hello\n" {
			t.Errorf("Expected one instance of 'hello', got %q", stdout)
		}
	})

	t.Run("flushing stdout, failure", func(t *testing.T) {
		stdout, _, _ := runCommand("-a", "3", "-c", "stdout.flush() or False", "-O", commandHello)
		if count := strings.Count(stdout, "hello"); count != 3 {
			t.Errorf("Expected 3 instances of 'hello', got %d", count)
		}
	})

	t.Run("flushing stdout, success", func(t *testing.T) {
		stdout, _, _ := runCommand("-a", "3", "-c", "stdout.flush() or attempt == 2", "-O", commandHello)
		if count := strings.Count(stdout, "hello"); count != 2 {
			t.Errorf("Expected 2 instances of 'hello', got %d", count)
		}
	})

	t.Run("flushing stdout, exit", func(t *testing.T) {
		stdout, _, _ := runCommand("-a", "3", "-c", "stdout.flush() or exit(0)", "-O", commandHello)
		if stdout != "hello\n" {
			t.Errorf("Expected one instance of 'hello', got %q", stdout)
		}
	})

	t.Run("flushing stdout without -O flag", func(t *testing.T) {
		_, stderr, err := runCommand("-c", "stdout.flush()", commandHello)

		if err == nil {
			t.Error("Expected an error, got nil")
		}

		if matched, _ := regexp.MatchString("has no .flush field or method", stderr); !matched {
			t.Error("Expected 'has no .flush field or method' in stderr")
		}
	})
}

func TestHoldStderr(t *testing.T) {
	t.Run("no holding stderr", func(t *testing.T) {
		_, stderr, _ := runCommand("-a", "3", "-c", "False", commandHello, "--stderr")
		if count := strings.Count(stderr, "hello"); count != 3 {
			t.Errorf("Expected 3 instances of 'hello', got %d", count)
		}
	})

	t.Run("holding stderr, failure", func(t *testing.T) {
		_, stderr, _ := runCommand("-a", "3", "-c", "False", "-E", commandHello, "--stderr")
		if stderr != "recur [00:00:00.0]: maximum 3 attempts reached\n" {
			t.Errorf("Expected empty stderr, got %q", stderr)
		}
	})

	t.Run("holding stderr, success", func(t *testing.T) {
		_, stderr, _ := runCommand("-a", "3", "-c", "attempt == 2", "-E", commandHello, "--stderr")
		if stderr != "hello\n" {
			t.Errorf("Expected one instance of 'hello', got %q", stderr)
		}
	})

	t.Run("flushing stderr, failure", func(t *testing.T) {
		_, stderr, _ := runCommand("-a", "3", "-c", "stderr.flush() or False", "-E", commandHello, "--stderr")
		if count := strings.Count(stderr, "hello"); count != 3 {
			t.Errorf("Expected 3 instances of 'hello', got %d", count)
		}
	})

	t.Run("flushing stderr, success", func(t *testing.T) {
		_, stderr, _ := runCommand("-a", "3", "-c", "stderr.flush() or attempt == 2", "-E", commandHello, "--stderr")
		if count := strings.Count(stderr, "hello"); count != 2 {
			t.Errorf("Expected 2 instances of 'hello', got %d", count)
		}
	})

	t.Run("flushing stderr, exit", func(t *testing.T) {
		_, stderr, _ := runCommand("-a", "3", "-c", "stderr.flush() or exit(0)", "-E", commandHello, "--stderr")
		if stderr != "hello\n" {
			t.Errorf("Expected one instance of 'hello', got %q", stderr)
		}
	})

	t.Run("flushing stderr without -E flag", func(t *testing.T) {
		_, stderr, err := runCommand("-c", "stderr.flush()", commandHello, "--stderr")

		if err == nil {
			t.Error("Expected an error, got nil")
		}

		if matched, _ := regexp.MatchString("has no .flush field or method", stderr); !matched {
			t.Error("Expected 'has no .flush field or method' in stderr")
		}
	})
}

// TestRandomSeedReproducibility tests that the same random seed produces identical jitter delays.
// We remove timestamps from log lines before comparison to avoid timing-related flakiness.
func TestRandomSeedReproducibility(t *testing.T) {
	args := []string{"-a", "5", "-j", "5ms", "-s", "123", "-v", commandExit99}

	removeTimestamps := func(s string) string {
		re := regexp.MustCompile(`recur \[\d{2}:\d{2}:\d{2}\.\d\]: `)
		return re.ReplaceAllString(s, "")
	}

	// Run with a specific random seed and capture stderr for the verbose output of delays.
	_, stderr1, err := runCommand(args...)
	if err == nil {
		t.Errorf("Expected an error, got nil")
		return
	}

	_, stderr2, err := runCommand(args...)
	if err == nil {
		t.Errorf("Expected an error, got nil")
		return
	}

	normalized1 := removeTimestamps(stderr1)
	normalized2 := removeTimestamps(stderr2)

	if normalized1 != normalized2 {
		t.Errorf("Standard error outputs are not reproducible with the same seed.\nNormalized stderr 1:\n%s\nNormalized stderr 2:\n%s", normalized1, normalized2)
	}
}

func TestJitterWithSpaces(t *testing.T) {
	_, stderr, err := runCommand("-a", "2", "-j", "1ms, 5ms", "-v", commandExit99)
	if err == nil {
		t.Errorf("Expected an error, got nil")
	}

	if matched, _ := regexp.MatchString(`waiting \d+ms`, stderr); !matched {
		t.Error("Expected 'waiting' message with duration in stderr")
	}
}

func TestReportEmpty(t *testing.T) {
	_, stderr, _ := runCommand("-R", "", "-a", "3", "-c", "False", commandHello)

	if strings.Contains(stderr, "Total attempts") || strings.Contains(stderr, "{") {
		t.Error("Expected no stats output when report is empty")
	}
}

func TestReportStderrJSON(t *testing.T) {
	_, stderr, _ := runCommand("-R", "json:-", "-a", "3", "-c", "False", commandExit99)

	if !strings.Contains(stderr, `{"attempts":3,`) {
		t.Error("Expected JSON report in stderr")
	}
}

func TestReportStderrText(t *testing.T) {
	_, stderr, _ := runCommand("-R", "text:-", "-a", "3", "-c", "False", commandExit99)

	for _, text := range []string{"Total attempts: 3\n", "Exit codes: 99, 99, 99\n"} {
		if !strings.Contains(stderr, text) {
			t.Errorf("Expected %q in stderr", text)
		}
	}
}

func TestReportFileJSON(t *testing.T) {
	tempDir := t.TempDir()
	jsonFile := filepath.Join(tempDir, "report.json")

	_, _, err := runCommand("-R", jsonFile, "-a", "3", "-c", "False", commandExit99)
	if err == nil {
		t.Errorf("Expected an error, got nil")
	}

	reportData, err := os.ReadFile(jsonFile)
	if err != nil {
		t.Fatalf("Failed to read report file: %v", err)
	}

	var report map[string]interface{}
	if err := json.Unmarshal(reportData, &report); err != nil {
		t.Fatalf("Failed to parse JSON report: %v", err)
	}

	if attempts, ok := report["attempts"].(float64); !ok || attempts != 3 {
		t.Errorf("Expected attempts to be 3, got %v", report["attempts"])
	}

	conditionMet, ok := report["condition_met"].([]interface{})
	if !ok {
		t.Errorf("Expected condition_met to be an array, got %T", report["condition_met"])
	}

	if len(conditionMet) != 3 {
		t.Errorf("Expected 3 condition_met values, got %d", len(conditionMet))
	}

	for i, met := range conditionMet {
		if metBool, ok := met.(bool); !ok || metBool != false {
			t.Errorf("Expected condition_met %d to be false, got %v", i, met)
		}
	}

	exitCodes, ok := report["exit_codes"].([]interface{})
	if !ok {
		t.Errorf("Expected exit_codes to be an array, got %T", report["exit_codes"])
	}

	if len(exitCodes) != 3 {
		t.Errorf("Expected 3 exit codes, got %d", len(exitCodes))
	}

	for i, code := range exitCodes {
		if codeFloat, ok := code.(float64); !ok || codeFloat != 99 {
			t.Errorf("Expected exit code %d to be 99, got %v", i, code)
		}
	}
}

func TestReportFileText(t *testing.T) {
	tempDir := t.TempDir()
	textFile := filepath.Join(tempDir, "report.txt")

	_, _, _ = runCommand("-R", textFile, "-a", "3", "-c", "False", commandExit99)

	reportData, err := os.ReadFile(textFile)
	if err != nil {
		t.Fatalf("Failed to read report file: %v", err)
	}

	reportText := string(reportData)

	for _, text := range []string{"Total attempts: 3\n", "Exit codes: 99, 99, 99\n"} {
		if !strings.Contains(reportText, text) {
			t.Errorf("Expected %q in report file", text)
		}
	}
}

func TestReportFormatOverride(t *testing.T) {
	t.Run("json prefix with .txt extension", func(t *testing.T) {
		tempDir := t.TempDir()
		file := filepath.Join(tempDir, "report.txt")

		_, _, _ = runCommand("-R", "json:"+file, "-a", "3", "-c", "False", commandExit99)

		reportData, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("Failed to read report file: %v", err)
		}

		var report map[string]interface{}
		if err := json.Unmarshal(reportData, &report); err != nil {
			t.Fatalf("Expected JSON format, got parse error: %v", err)
		}
	})

	t.Run("text prefix with .json extension", func(t *testing.T) {
		tempDir := t.TempDir()
		file := filepath.Join(tempDir, "report.json")

		_, _, _ = runCommand("-R", "text:"+file, "-a", "3", "-c", "False", commandExit99)

		reportData, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("Failed to read report file: %v", err)
		}

		reportText := string(reportData)
		if strings.Contains(reportText, `"attempts"`) {
			t.Error("Expected text format, got JSON")
		}

		if !strings.Contains(reportText, "Total attempts:") {
			t.Error("Expected text format with 'Total attempts:'")
		}
	})
}

func TestConditionFile(t *testing.T) {
	t.Run("succeed on code 0", func(t *testing.T) {
		tempDir := t.TempDir()
		condFile := filepath.Join(tempDir, "cond.star")
		os.WriteFile(condFile, []byte(`
def main():
    code_le_zero = code <= 0
    code_ge_zero = code >= 0

    return code_le_zero and code_ge_zero
`), 0644)

		_, _, err := runCommand("-C", condFile, commandHello)
		if err != nil {
			t.Errorf("Expected no error, got %v", err)
		}
	})

	t.Run("fail on code 99", func(t *testing.T) {
		tempDir := t.TempDir()
		condFile := filepath.Join(tempDir, "cond.star")
		os.WriteFile(condFile, []byte(`
def main():
    return code != 99
`), 0644)

		_, stderr, err := runCommand("-a", "2", "-C", condFile, commandExit99)
		if err == nil {
			t.Error("Expected an error, got nil")
		}
		if matched, _ := regexp.MatchString("maximum 2 attempts reached", stderr); !matched {
			t.Error("Expected 'maximum 2 attempts reached' in stderr")
		}
	})

	t.Run("main returns False", func(t *testing.T) {
		tempDir := t.TempDir()
		condFile := filepath.Join(tempDir, "cond.star")
		os.WriteFile(condFile, []byte(`
RANGE = range(10)

def main():
    return bool([i for i in RANGE if False])
`), 0644)

		_, stderr, err := runCommand("-a", "2", "-C", condFile, commandExit99)
		if err == nil {
			t.Error("Expected an error, got nil")
		}
		if matched, _ := regexp.MatchString("maximum 2 attempts reached", stderr); !matched {
			t.Error("Expected 'maximum 2 attempts reached' in stderr")
		}
	})

	t.Run("missing condition function", func(t *testing.T) {
		tempDir := t.TempDir()
		condFile := filepath.Join(tempDir, "cond.star")
		os.WriteFile(condFile, []byte("x = 1\n"), 0644)

		_, stderr, err := runCommand("-a", "2", "-C", condFile, commandExit99)
		if err == nil {
			t.Error("Expected an error, got nil")
		}
		if matched, _ := regexp.MatchString("must define", stderr); !matched {
			t.Error("Expected 'must define' in stderr")
		}
	})

	t.Run("mutually exclusive with -c", func(t *testing.T) {
		tempDir := t.TempDir()
		condFile := filepath.Join(tempDir, "cond.star")
		os.WriteFile(condFile, []byte(`
def main():
    return True
`), 0644)

		_, stderr, err := runCommand("-c", "True", "-C", condFile, commandHello)
		if err == nil {
			t.Error("Expected an error, got nil")
		}
		if exitErr, ok := err.(*exec.ExitError); !ok || exitErr.ExitCode() != 2 {
			t.Errorf("Expected exit status 2, got %v", err)
		}
		if matched, _ := regexp.MatchString("mutually exclusive", stderr); !matched {
			t.Error("Expected 'mutually exclusive' in stderr")
		}
	})
}
