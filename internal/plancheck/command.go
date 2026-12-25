package plancheck

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strings"
)

// windowMaxS is the longest window the API samples, and the one asked for
// without a flag: the budgets are made from it.
const windowMaxS = 300

var versionForm = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// Command is `viafrei-api plan-check`: it judges a read of the API version
// `version`, this build's own, and answers the exit code: Green, Red, or
// Unchecked, which also a wrong flag gives.
func Command(args []string, version string, list []byte, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("plan-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	file := fs.String("read", "-", "the answer of GET /v1/ops/statements: a file, or - for the standard input")
	from := fs.String("api-version", "", "the version of the API the read was taken from (vX.Y.Z); it must be this build's")
	window := fs.Float64("window", windowMaxS, "the window asked for, in seconds: a shorter one in the read cannot be judged")
	r := DefaultRules
	fs.Float64Var(&r.MinExercised, "min-exercised", r.MinExercised, "the least share of the listed statements that must have calls in the window")
	fs.Float64Var(&r.MinCalls, "min-calls", r.MinCalls, "the fewest calls a statement's time is judged from")
	fs.Float64Var(&r.ReplanMinCalls, "replan-min-calls", r.ReplanMinCalls, "the fewest calls a statement's plans are judged from")
	fs.Float64Var(&r.ReplanMaxShare, "replan-max-share", r.ReplanMaxShare, "the largest share of its calls a statement may be planned on")
	if err := fs.Parse(args); err != nil {
		return Unchecked
	}
	v := func() Verdict {
		if fs.NArg() > 0 {
			return unchecked(fmt.Errorf("unknown argument %q", fs.Arg(0)))
		}
		if err := r.check(*window); err != nil {
			return unchecked(err)
		}
		if err := sameVersion(version, *from); err != nil {
			return unchecked(err)
		}
		l, err := ParseList(list)
		if err != nil {
			return unchecked(err)
		}
		raw, err := input(*file, stdin)
		if err != nil {
			return unchecked(err)
		}
		read, err := ParseRead(raw)
		if err != nil {
			return unchecked(err)
		}
		if read.Seconds < *window {
			return unchecked(fmt.Errorf("the read holds a window of %s s, shorter than the %s s asked", plain(read.Seconds), plain(*window)))
		}
		return Judge(l, read, r)
	}()
	fmt.Fprintln(stdout, strings.Join(v.Lines, "\n"))
	return v.Code
}

func input(file string, stdin io.Reader) ([]byte, error) {
	if file == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(file) //nolint:gosec // the operator names the file
}

func whole(n float64) bool { return n >= 1 && n == math.Trunc(n) && !math.IsInf(n, 0) }

func (r Rules) check(window float64) error {
	if !whole(window) || window > windowMaxS {
		return fmt.Errorf("-window must be a whole number of seconds from 1 to %d", windowMaxS)
	}
	if !(r.MinExercised > 0 && r.MinExercised <= 1) { // NaN is neither
		return errors.New("-min-exercised must be a share above 0 and at most 1")
	}
	if !whole(r.MinCalls) {
		return errors.New("-min-calls must be a whole number, at least 1")
	}
	if !whole(r.ReplanMinCalls) {
		return errors.New("-replan-min-calls must be a whole number, at least 1")
	}
	if !(r.ReplanMaxShare >= 0 && r.ReplanMaxShare < 1) {
		return errors.New("-replan-max-share must be a share of at least 0 and under 1")
	}
	return nil
}

// sameVersion refuses a read of another version than this build's: its list
// holds for its own statements only.
func sameVersion(own, from string) error {
	if !versionForm.MatchString(own) {
		return fmt.Errorf("this build has no release version (%q), so its list is no release's", own)
	}
	if !versionForm.MatchString(from) {
		return fmt.Errorf("-api-version must be the version the read came from (vX.Y.Z), got %q", from)
	}
	own, from = strings.TrimPrefix(own, "v"), strings.TrimPrefix(from, "v")
	if own != from {
		return fmt.Errorf("the statement list is of viafrei-api %s, the read of %s: run the check of that release", own, from)
	}
	return nil
}
