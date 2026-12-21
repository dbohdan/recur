// Copyright (c) 2023-2025 D. Bohdan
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
	"errors"
	"fmt"
	"log"
	"regexp"
	"time"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

const (
	conditionFnName        = "main"
	starlarkVarFlushStderr = "_flush_stderr"
	starlarkVarFlushStdout = "_flush_stdout"
	methodNameSearch       = "search"
)

type conditionEvalResult struct {
	Success     bool
	FlushStdout bool
	FlushStderr bool
}

func StarlarkExit(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var code starlark.Value
	if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 1, &code); err != nil {
		return nil, err
	}

	if _, ok := code.(starlark.NoneType); ok {
		return starlark.None, &exitRequestError{Code: int(exitCodeCommandNotFound)}
	}

	if codeInt, ok := code.(starlark.Int); ok {
		exitCode, ok := codeInt.Int64()
		if !ok {
			return nil, errors.New("exit code too large")
		}

		return starlark.None, &exitRequestError{Code: int(exitCode)}
	}

	return nil, errors.New("exit code wasn't 'int' or 'None'")
}

func StarlarkInspect(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var prefix starlark.String
	var value starlark.Value

	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "value", &value, "prefix?", &prefix); err != nil {
		return nil, err
	}

	prefixStr := ""
	if prefix.Len() > 0 {
		prefixStr = prefix.GoString()
	}

	log.Printf("inspect: %s%v\n", prefixStr, value)

	return value, nil
}

// starlarkIOBuffer is a starlark.Value that represents a buffer
// (like stdin or stdout) and provides methods to interact with it.
type starlarkIOBuffer struct {
	methods starlark.StringDict
}

// String returns the string representation of the buffer.
func (b *starlarkIOBuffer) String() string { return "<io_buffer>" }

// Type returns the type of the value.
func (b *starlarkIOBuffer) Type() string { return "io_buffer" }

// Freeze makes the value immutable.
func (b *starlarkIOBuffer) Freeze() {}

// Truth returns the truth value of the buffer.
func (b *starlarkIOBuffer) Truth() starlark.Bool { return starlark.True }

// Hash returns a hash value for the buffer.
func (b *starlarkIOBuffer) Hash() (uint32, error) {
	return 0, fmt.Errorf("unhashable type: %s", b.Type())
}

// Attr returns the value of a field or method.
//
//nolint:nilnil,unparam
func (b *starlarkIOBuffer) Attr(name string) (starlark.Value, error) {
	if val, ok := b.methods[name]; ok {
		return val, nil
	}

	// starlark.NoSuchAttrError is handled by Starlark.
	return nil, nil
}

// AttrNames returns a list of attribute names.
func (b *starlarkIOBuffer) AttrNames() []string {
	names := make([]string, 0, len(b.methods))

	for name := range b.methods {
		names = append(names, name)
	}

	return names
}

func flushLocal(thread *starlark.Thread, varName string) bool {
	if v := thread.Local(varName); v != nil {
		if flushVal, ok := v.(starlark.Value); ok {
			return flushVal == starlark.True
		}
	}

	return false
}

func makeFlushMethod(varName string) *starlark.Builtin {
	return starlark.NewBuiltin("flush", func(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if err := starlark.UnpackPositionalArgs(b.Name(), args, kwargs, 0); err != nil {
			return nil, err
		}

		thread.SetLocal(varName, starlark.True)

		return starlark.None, nil
	})
}

func makeSearchMethod(content []byte) *starlark.Builtin {
	return starlark.NewBuiltin(methodNameSearch, func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		var pattern starlark.String
		var group starlark.Value = starlark.None
		var defaultValue starlark.Value = starlark.None

		if err := starlark.UnpackArgs(b.Name(), args, kwargs, "pattern", &pattern, "group?", &group, "default?", &defaultValue); err != nil {
			return nil, err
		}

		if content == nil {
			return defaultValue, nil
		}

		re, err := regexp.Compile(pattern.GoString())
		if err != nil {
			return nil, fmt.Errorf("invalid regexp pattern: %w", err)
		}

		matches := re.FindSubmatch(content)
		if matches == nil {
			return defaultValue, nil
		}

		// If group is not specified, return the list of matches.
		if _, ok := group.(starlark.NoneType); ok {
			starlarkMatches := make([]starlark.Value, len(matches))

			for i, match := range matches {
				if match == nil {
					starlarkMatches[i] = starlark.None
				} else {
					starlarkMatches[i] = starlark.String(string(match))
				}
			}

			return starlark.NewList(starlarkMatches), nil
		}

		// If group is specified, return the specified group.
		groupInt, ok := group.(starlark.Int)
		if !ok {
			return nil, errors.New("group must be an integer")
		}

		groupIndex, ok := groupInt.Int64()
		if !ok {
			return nil, errors.New("group index too large")
		}

		if groupIndex < 0 || groupIndex >= int64(len(matches)) {
			return defaultValue, nil
		}

		match := matches[groupIndex]
		if match == nil {
			return defaultValue, nil
		}

		return starlark.String(string(match)), nil
	})
}

func makeIOBuffer(content []byte, flushVarName string, enable bool) starlark.Value {
	if !enable {
		return starlark.None
	}

	methods := starlark.StringDict{
		methodNameSearch: makeSearchMethod(content),
	}

	if flushVarName != "" {
		methods["flush"] = makeFlushMethod(flushVarName)
	}

	return &starlarkIOBuffer{
		methods: methods,
	}
}

// checkCondition parses a condition expression without evaluating it.
// It's used to syntax errors before the first attempt rather than after the command has already run.
// It uses the same parser options as evaluateCondition, so anything it accepts the evaluator also accepts.
func checkCondition(expr string) error {
	_, err := syntax.LegacyFileOptions().ParseExpr("", expr, 0)

	return err
}

func evaluateCondition(attemptInfo attempt, expr string, conditionFile string, stdinContent []byte, stdoutContent []byte, stderrContent []byte, replayStdin bool, holdStdout bool, holdStderr bool) (conditionEvalResult, error) {
	//nolint:exhaustruct
	thread := &starlark.Thread{Name: "condition"}

	var code starlark.Value
	if attemptInfo.CommandFound {
		code = starlark.MakeInt(attemptInfo.ExitCode)
	} else {
		code = starlark.None
	}

	stdin := makeIOBuffer(stdinContent, "", replayStdin)
	stdout := makeIOBuffer(stdoutContent, starlarkVarFlushStdout, holdStdout)
	stderr := makeIOBuffer(stderrContent, starlarkVarFlushStderr, holdStderr)

	env := starlark.StringDict{
		"exit":    starlark.NewBuiltin("exit", StarlarkExit),
		"inspect": starlark.NewBuiltin("inspect", StarlarkInspect),

		"attempt":             starlark.MakeInt(attemptInfo.Number),
		"attempt_since_reset": starlark.MakeInt(attemptInfo.NumberSinceReset),
		"code":                code,
		"command_found":       starlark.Bool(attemptInfo.CommandFound),
		"max_attempts":        starlark.MakeInt(attemptInfo.MaxAttempts),
		"stderr":              stderr,
		"stdin":               stdin,
		"stdout":              stdout,
		"time":                starlark.Float(float64(attemptInfo.Duration) / float64(time.Second)),
		"total_time":          starlark.Float(float64(attemptInfo.TotalTime) / float64(time.Second)),
	}

	var val starlark.Value
	var err error

	if conditionFile == "" {
		val, err = starlark.EvalOptions(syntax.LegacyFileOptions(), thread, "", expr, env)
	} else {
		var globals starlark.StringDict

		globals, err = starlark.ExecFileOptions(syntax.LegacyFileOptions(), thread, conditionFile, nil, env)
		if err != nil {
			// The condition file may change between attempts (if the user edits or replaces it).
			// A failure to load or parse it is thereforce non-fatal.
			// We log the error and treat this attempt as a failure instead of terminating the retry loop.
			log.Printf("condition file error: %v", err)

			return conditionEvalResult{
				Success:     false,
				FlushStdout: false,
				FlushStderr: false,
			}, nil
		}

		conditionFn, ok := globals[conditionFnName]
		if !ok {
			// Missing the required function is treated as a non-fatal error because the user can edit the file.
			log.Printf("condition file error: must define a '%v' function", conditionFnName)

			return conditionEvalResult{
				Success:     false,
				FlushStdout: false,
				FlushStderr: false,
			}, nil
		}

		val, err = starlark.Call(thread, conditionFn, nil, nil)
	}

	flushStdout := flushLocal(thread, starlarkVarFlushStdout)
	flushStderr := flushLocal(thread, starlarkVarFlushStderr)

	var exitErr *exitRequestError

	if errors.As(err, &exitErr) {
		return conditionEvalResult{
			Success:     false,
			FlushStdout: flushStdout,
			FlushStderr: flushStderr,
		}, exitErr
	}

	if err != nil {
		return conditionEvalResult{
			Success:     false,
			FlushStdout: false,
			FlushStderr: false,
		}, err
	}

	success := bool(val.Truth())
	flushStdout = flushStdout || success
	flushStderr = flushStderr || success

	return conditionEvalResult{
		Success:     success,
		FlushStdout: flushStdout,
		FlushStderr: flushStderr,
	}, nil
}
