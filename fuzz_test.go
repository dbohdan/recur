// Copyright (c) 2026 D. Bohdan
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
	"strings"
	"testing"
)

// The fuzz tests in this file check expandOptionGroups and findHelpOrVersion as pure functions against a simple, independent reference model of the grammar.

// model describes recur's options as the grammar defines them.
type model struct {
	// options are the indices of option arguments (not values, not the tail).
	options []int
	// values maps the index of an option to the index of its value if the option takes one.
	values map[int]int
	// tail is the index of "--" or the first non-option argument, or len(args).
	tail int
	// badShort lists the indices of short-option arguments that cannot be parsed (unknown letter or glued value).
	// expandOptionGroups must reject these.
	badShort []int
	// badLong lists the indices of unknown long options.
	// expandOptionGroups leaves these for the main option loop to report.
	badLong []int
}

// hasOptionValue reports whether the option at args[i] has a value, and consumes it.
// Everything qualifies as a value except "--".
// "--" that always ends recur's options.
func hasOptionValue(args []string, i int) bool {
	if i+1 >= len(args) {
		return false
	}

	return args[i+1] != "--"
}

// endOfArgs reports whether i is the last argument.
func endOfArgs(args []string, i int) bool {
	return i+1 >= len(args)
}

// modelOptions walks args left to right.
// It processes each option argument: either a long option, a single short option, or a group.
// If an option takes a value (as a single option or the last in a group), it consumes the next argument.
func modelOptions(args []string) model {
	m := model{values: map[int]int{}, tail: len(args)}

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if isOptionEnd(arg) {
			m.tail = i

			return m
		}

		if !strings.HasPrefix(arg, "-") {
			m.tail = i

			return m
		}

		letters := strings.TrimPrefix(arg, "-")
		if strings.HasPrefix(letters, "-") {
			// Long option.
			// The implementation leaves them for the main option loop to report, so the walk continues past them.
			takesValue, known := longOptionTakesValue(arg)
			if !known {
				m.badLong = append(m.badLong, i)

				continue
			}

			m.options = append(m.options, i)

			if takesValue {
				if endOfArgs(args, i) {
					return m
				}

				if hasOptionValue(args, i) {
					m.values[i] = i + 1
					i++
				}
			}

			continue
		}

		runes := []rune(letters)
		if len(runes) == 0 {
			// Bare "-" is a malformed option that the main option loop reports.
			m.badLong = append(m.badLong, i)

			continue
		}

		if len(runes) == 1 {
			// A single short option, either known or not.
			takesValue, known := shortOptionTakesValue(runes[0])
			if !known {
				m.badLong = append(m.badLong, i)

				continue
			}

			m.options = append(m.options, i)

			if takesValue && hasOptionValue(args, i) {
				m.values[i] = i + 1
				i++
			}

			continue
		}

		bad := false

		for idx, letter := range runes {
			takesValue, known := shortOptionTakesValue(letter)
			if !known || (takesValue && idx != len(runes)-1) {
				m.badShort = append(m.badShort, i)
				bad = true

				break
			}
		}

		if bad {
			continue
		}

		m.options = append(m.options, i)

		if takesValue, _ := shortOptionTakesValue(runes[len(runes)-1]); takesValue {
			if endOfArgs(args, i) {
				return m
			}

			if hasOptionValue(args, i) {
				m.values[i] = i + 1
				i++
			}
		}
	}

	return m
}

// modelLetters concatenates the letters of every short option (a group contributes all of its letters).
func modelLetters(args []string, m model) string {
	var sb strings.Builder

	for _, i := range m.options {
		arg := args[i]
		if strings.HasPrefix(arg, "--") {
			continue
		}

		sb.WriteString(strings.TrimPrefix(arg, "-"))
	}

	return sb.String()
}

// modelHelpVersion finds the first request for help or version.
// Unlike modelOptions, it looks at every option argument.
// A request for help inside a malformed group still counts.
// Only the values of options that take them options are skipped, and only when the option itself is known.
func modelHelpVersion(args []string, m model) (bool, bool) {
	isValue := map[int]bool{}
	for _, v := range m.values {
		isValue[v] = true
	}

	for i := 0; i < m.tail; i++ {
		if isValue[i] {
			continue
		}

		arg := args[i]
		switch arg {
		case "--help":
			return true, false

		case "--version":
			return false, true
		}

		if strings.HasPrefix(arg, "--") {
			continue
		}

		for _, letter := range strings.TrimPrefix(arg, "-") {
			switch letter {
			case shortFlagHelp:
				return true, false

			case shortFlagVersion:
				return false, true
			}
		}
	}

	return false, false
}

func argsFromRaw(raw string) []string {
	if raw == "" {
		return nil
	}

	return strings.Fields(raw)
}

var fuzzSeeds = []string{
	"", "-", "--", "---", "----", "-u", "-uv", "-uFv", "-vv", "-vvv", "-vvvvvv",
	"-hV", "-Vh", "-h", "-V", "--help", "--version", "--verbose",
	"-uvd 1s", "-uvd1s", "-a5", "-uX", "-uXd1s", "-d -1s", "-a -1", "-c -h",
	"-c False -h", "-a 5 -h", "-- -uv", "-- -h", "cmd -h", "-uv cmd -h",
	"-Ef", "-EF", "-c True -C cond.star -h", "-vvvvvv -h", "-uc -h", "--wrong -uXh",
	"-d -33.99s", "-j 1ms, 5ms", "-R json:-", "-uu", "-hh", "-u -v", "-uV", "-Vv",
	"-h -V", "-é", "-ué", "-1", "-1s", "-1s -h", "-u1", "-X", "-Xd", "-dX", "-hX",
	"-c", "-a", "-c -c -h", "-cc -h", "-ucX -h", "-hVX", "-XhV", "-éh", "-hé",
	"-a5 -h", "-uvd1s -h", "--wrong", "--wrong --wrong", "--wrong cmd", "cmd",
	"-u -d 1s -v cmd -- -h", "-ua -1 cmd", "-uc -V cmd", "-c --help",
	// "--" is never a value: it ends recur's options.
	"-a --", "-a -- cmd", "-d -- cmd", "-R -- cmd", "-c -- cmd", "-ua -- cmd", "-uvd -- cmd",
	"-a -- -h", "-c -- -h", "-- -- cmd", "-a -- -- cmd", "-a -- -a 1 cmd", "--delay -- cmd",
}

// FuzzExpandOptionGroups checks that expanding groups is a pure, lossless rewriting of recur's options for arbitrary inputs.
func FuzzExpandOptionGroups(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		args := argsFromRaw(raw)

		m := modelOptions(args)

		out, err := expandOptionGroups(args)

		// expandOptionGroups rejects an unparseable short-option argument and nothing else (unknown long options are left to the main option loop).
		if (err != nil) != (len(m.badShort) > 0) {
			t.Fatalf("expandOptionGroups(%q) error = %v, model says badShort = %v", args, err, m.badShort)
		}

		if err != nil {
			// expandOptionGroups stops at the first bad group.
			// It tells you what the group is with the specific letter that is the problem.
			first := args[m.badShort[0]]
			if !strings.Contains(err.Error(), first) {
				t.Errorf("error %q does not name the offending argument %q", err, first)
			}

			namesLetter := false

			for _, letter := range strings.TrimPrefix(first, "-") {
				if strings.Contains(err.Error(), "-"+string(letter)+" in "+first) ||
					strings.Contains(err.Error(), "-"+string(letter)+" takes a value") {
					namesLetter = true

					break
				}
			}

			if !namesLetter {
				t.Errorf("error %q does not say which letter of %q is the problem", err, first)
			}

			return
		}

		// The output is a normal form; expanding it again changes nothing.
		again, err2 := expandOptionGroups(out)
		if err2 != nil {
			t.Fatalf("second expansion failed for %q -> %q: %v", args, out, err2)
		}

		if strings.Join(again, "\x00") != strings.Join(out, "\x00") {
			t.Errorf("expansion is not idempotent: %q -> %q -> %q", args, out, again)
		}

		// The output never contains a group among its options.
		// (A value or a command argument may still look like one: "-d -1s".)
		outModel := modelOptions(out)
		for _, i := range outModel.options {
			if !strings.HasPrefix(out[i], "--") && len([]rune(strings.TrimPrefix(out[i], "-"))) > 1 {
				t.Errorf("output still contains an option group: %q in %q", out[i], out)
			}
		}

		// Expansion neither drops nor invents option letters.
		inLetters := modelLetters(args, m)
		outLetters := modelLetters(out, modelOptions(out))
		if inLetters != outLetters {
			t.Errorf("option letters changed: %q -> %q (%q -> %q)", args, out, inLetters, outLetters)
		}

		// Every value in the input appears verbatim as the value of the same option in the output, and the tail is byte-identical.
		// Compare the full (option, value) sequences so that repeated options and long options are covered too.
		pairs := func(a []string, mdl model) []string {
			var outPairs []string

			for _, i := range mdl.options {
				val, has := mdl.values[i]
				if !has {
					continue
				}

				flag := a[i]
				if !strings.HasPrefix(flag, "--") {
					flag = "-" + flag[len(flag)-1:]
				}

				outPairs = append(outPairs, flag+"="+a[val])
			}

			return outPairs
		}

		if inPairs, outPairs := pairs(args, m), pairs(out, outModel); strings.Join(inPairs, "\x00") != strings.Join(outPairs, "\x00") {
			t.Errorf("option values changed: %q -> %q (%q -> %q)", args, out, inPairs, outPairs)
		}

		inTail := args[m.tail:]
		outTail := out[outModel.tail:]
		if strings.Join(inTail, "\x00") != strings.Join(outTail, "\x00") {
			t.Errorf("tail changed: %q -> %q", inTail, outTail)
		}
	})
}

// FuzzFindHelpOrVersion checks that help and version are not distakenly detected in a value or part of the command.
func FuzzFindHelpOrVersion(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		args := argsFromRaw(raw)

		help, version := findHelpOrVersion(args)

		// The scan is independent of whether the command line parses.
		m := modelOptions(args)
		wantHelp, wantVersion := modelHelpVersion(args, m)

		if help != wantHelp || version != wantVersion {
			t.Errorf("findHelpOrVersion(%q) = (%v, %v), want (%v, %v)", args, help, version, wantHelp, wantVersion)
		}

		if help && version {
			t.Errorf("findHelpOrVersion(%q) returned both help and version", args)
		}
	})
}

// FuzzGroupsAndHelpAgree checks that expansion and the help scan agree on which arguments are values.
// If expansion succeeds, every "-h"/"-V" that survives as an option must have been reported, and everything reported must survive as an option.
func FuzzGroupsAndHelpAgree(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		args := argsFromRaw(raw)

		help, version := findHelpOrVersion(args)

		out, err := expandOptionGroups(args)
		if err != nil {
			// If the command line doesn't parse, help may still have been requested from a malformed group ("-uXh").

			return
		}

		outModel := modelOptions(out)
		outHelp, outVersion := modelHelpVersion(out, outModel)

		if help != outHelp || version != outVersion {
			t.Errorf("help/version before expansion (%v, %v) != after (%v, %v) for %q -> %q",
				help, version, outHelp, outVersion, args, out)
		}
	})
}
