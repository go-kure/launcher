package kurel

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/go-kure/launcher/pkg/errors"
	"github.com/go-kure/launcher/pkg/oam"
)

func newProfileTuneCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "tune <file>",
		Short: "Settle what a platform file leaves open, with you",
		Long: `Tune goes through what "kurel profile check" prints for a platform file, one
entry at a time: kurel profile tune platform.yaml. Where the file has a line with
a single "#" for an entry, it shows that line before and after, and you accept or
skip it. A line the file calls an example is not offered: you write your own
value there. Where it has no line, it shows what to write.

At the end it shows what changed and asks once whether to write the file. Until
then you can take a change back or take up a skipped entry. Answering no,
quitting, end of input and an interrupt write nothing. Every byte you did not
change stays as it is.

It needs a terminal, and no cluster. The exit status is 0 when the file is
written or has no open point, 2 when nothing is written and open points are
left, and 1 where the file is refused or cannot be read or written. An
interrupt ends it as it ends any program.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !onTerminal(cmd.InOrStdin(), cmd.OutOrStdout()) {
				return errors.Errorf(`profile tune asks its questions on a terminal; without one, "kurel profile check %s" prints what is open`, args[0])
			}
			return runProfileTune(cmd.InOrStdin(), cmd.OutOrStdout(), args[0])
		},
	}
}

// onTerminal says whether in and out are both a terminal.
func onTerminal(in io.Reader, out io.Writer) bool {
	from, fromFile := in.(*os.File)
	to, toFile := out.(*os.File)
	return fromFile && toFile && term.IsTerminal(int(from.Fd())) && term.IsTerminal(int(to.Fd()))
}

// errQuit ends a run that the user left, by "q" or by the end of the input.
var errQuit = errors.New("quit")

// tuneQuestion is one thing a run asks: an entry of the check, or one fact of it.
type tuneQuestion struct {
	key string
	// label names it in the list of skipped ones.
	label string
	point oam.ProfileOpenPoint
	// choices are the ways the "#" lines settle it, of which one is taken, and
	// none where the file has no such line that can be taken as it is.
	choices [][]oam.ProfileFix
	// examples are the "#" lines the file calls an example, which the user
	// writes their own value on.
	examples []oam.ProfileFix
}

// tuneQuestions are what points ask, in their order. An entry the file does not
// offer is asked only where it has a "#" line.
func tuneQuestions(points []oam.ProfileOpenPoint) []tuneQuestion {
	var questions []tuneQuestion
	for _, p := range points {
		sets, separate := p.Switches()
		if p.NotOffered && len(sets) == 0 {
			continue
		}
		var choices [][]oam.ProfileFix
		var examples []oam.ProfileFix
		for _, set := range sets {
			if !slices.ContainsFunc(set, func(fix oam.ProfileFix) bool { return fix.Example }) {
				choices = append(choices, set)
				continue
			}
			for _, fix := range set {
				if !slices.Contains(examples, fix) {
					examples = append(examples, fix)
				}
			}
		}
		label := p.Subject + ": " + p.Missing
		if !separate {
			key := p.Subject + "\x00" + p.Missing
			for _, fix := range p.Fixes {
				key += "\x00" + fix.Path
			}
			questions = append(questions, tuneQuestion{key: key, label: label, point: p, choices: choices, examples: examples})
			continue
		}
		// Each line that can be taken is asked by itself, the examples in one.
		for _, set := range choices {
			line := set[len(set)-1].YAML
			questions = append(questions, tuneQuestion{
				key: p.Subject + "\x00" + line, label: p.Subject + ": " + line, point: p, choices: [][]oam.ProfileFix{set},
			})
		}
		if len(examples) > 0 {
			questions = append(questions, tuneQuestion{
				key: p.Subject + "\x00examples", label: p.Subject + ": examples", point: p, examples: examples,
			})
		}
	}
	return questions
}

// tuneAnswer is a question that was asked. Its number is its place among them.
type tuneAnswer struct {
	number  int
	key     string
	subject string
	label   string
	// done is unset where the user takes the answer back.
	done bool
	// fixes are the "#" lines that were switched on, and none for a skip.
	fixes    []oam.ProfileFix
	was, now []string
}

type tuneSession struct {
	// target is the file path named when it was read: a link is followed.
	path, target   string
	name           string
	in             *bufio.Reader
	out            io.Writer
	original, data []byte
	answers        []*tuneAnswer
	// asked is the subject of the last question.
	asked string
	// applied are the answers that changed data, in the order they did.
	applied []*tuneAnswer
}

// runProfileTune asks about the file at path and writes it if the user says so.
func runProfileTune(in io.Reader, out io.Writer, path string) error {
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return errors.Wrapf(err, "reading profile file %q", path)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return errors.Wrapf(err, "reading profile file %q", path)
	}
	if err := oam.CheckProfileLineEnds(data); err != nil {
		return errors.Wrapf(err, "reading profile file %q", path)
	}
	points, err := oam.OpenProfilePoints(data)
	if err != nil {
		return refusedProfile(path, data, err)
	}
	s := &tuneSession{
		path: path, target: target, name: filepath.Base(path),
		in: bufio.NewReader(in), out: out,
		original: data, data: data,
	}

	questions := tuneQuestions(points)
	open := 0
	for _, q := range questions {
		if !q.point.NotOffered {
			open++
		}
	}
	found := "no open points"
	switch {
	case open == 1:
		found = "1 open point"
	case open > 1:
		found = strconv.Itoa(open) + " open points"
	}
	if more := len(questions) - open; more > 0 {
		found += ", and " + strconv.Itoa(more) + " more to look at"
	}
	printf(out, "%s: %s\n", s.name, found)

	wrote, err := s.run()
	switch {
	case errors.Is(err, errQuit):
		printf(out, "\nNothing written.\n")
	case err != nil:
		return err
	case !wrote && len(s.answers) > 0:
		printf(out, "Nothing written.\n")
	}
	if !wrote && open > 0 {
		return openPointsStatus
	}
	return nil
}

// run asks until every question is answered, then whether to write the file, and
// says whether it wrote it.
func (s *tuneSession) run() (bool, error) {
	for {
		points, err := oam.OpenProfilePoints(s.data)
		if err != nil {
			return false, refusedProfile(s.path, s.data, err)
		}
		questions := tuneQuestions(points)
		var next *tuneQuestion
		unasked := 0
		for i, q := range questions {
			answer := s.answered(q.key)
			if answer == nil {
				unasked++
			}
			if next == nil && (answer == nil || !answer.done) {
				next = &questions[i]
			}
		}
		if next != nil {
			if err := s.ask(*next, len(s.answers)+unasked); err != nil {
				return false, err
			}
			continue
		}

		listed := s.summary(points, questions)
		if len(s.applied) == 0 {
			return false, nil
		}
		number, err := s.confirm(listed)
		switch {
		case err != nil:
			return false, err
		case number == writeNo:
			return false, nil
		case number == writeYes:
			if err := replaceFile(s.path, s.target, s.original, s.data); err != nil {
				return false, err
			}
			printf(s.out, "%s written.\n", s.name)
			return true, nil
		}
		s.takeBack(s.answers[number-1])
	}
}

func (s *tuneSession) answered(key string) *tuneAnswer {
	for _, a := range s.answers {
		if a.key == key {
			return a
		}
	}
	return nil
}

// read prints prompt and returns the line the user types.
func (s *tuneSession) read(prompt string) (string, error) {
	printf(s.out, "%s > ", prompt)
	line, err := s.in.ReadString('\n')
	switch {
	case errors.Is(err, io.EOF):
		return "", errQuit
	case err != nil:
		return "", errors.Wrap(err, "reading the answer")
	}
	return strings.TrimSpace(line), nil
}

// choose asks for one of keys, until the answer is one. "q" quits.
func (s *tuneSession) choose(prompt string, keys ...string) (string, error) {
	for {
		answer, err := s.read(prompt)
		switch {
		case err != nil:
			return "", err
		case answer == "q":
			return "", errQuit
		case slices.Contains(keys, answer):
			return answer, nil
		}
	}
}

// ask puts q to the user and records the answer.
func (s *tuneSession) ask(q tuneQuestion, total int) error {
	answer := s.answered(q.key)
	if answer == nil {
		answer = &tuneAnswer{number: len(s.answers) + 1, key: q.key}
		s.answers = append(s.answers, answer)
	}
	p := q.point
	answer.subject, answer.label = p.Subject, q.label
	answer.fixes, answer.was, answer.now = nil, nil, nil

	where := "line " + strconv.Itoa(p.Line) + ", " + p.Subject
	if p.NotOffered {
		where = "not in this file, " + p.Subject
	}
	printf(s.out, "\n%d of %d · %s\n", answer.number, total, where)
	// An entry that is asked in several questions is printed once.
	if _, separate := p.Switches(); !separate || s.asked != p.Subject {
		printf(s.out, "  %s: %s\n", p.Missing, p.Effect)
		if p.Advice != "" {
			printf(s.out, "  %s\n", strings.ReplaceAll(p.Advice, "\n", "\n  "))
		}
	}
	s.asked = p.Subject

	if len(q.choices) == 0 {
		if len(q.examples) > 0 {
			s.showExamples(q.examples)
		}
		if _, err := s.choose("[s] skip  [q] quit", "s"); err != nil {
			return err
		}
		answer.done = true
		return nil
	}
	fixes := q.choices[0]
	if len(q.choices) > 1 {
		var err error
		if fixes, err = s.pick(q.choices); err != nil || fixes == nil {
			answer.done = err == nil
			return err
		}
	}

	was, now := s.lines(fixes)
	printf(s.out, "\n")
	for i := range was {
		printf(s.out, "  - %s\n  + %s\n", was[i], now[i])
	}
	for {
		key, err := s.choose("[y] accept  [s] skip  [q] quit", "y", "s")
		if err != nil {
			return err
		}
		if key == "s" {
			break
		}
		changed, err := oam.SwitchOnProfile(s.data, fixes)
		if err != nil {
			printf(s.out, "not done: %v\nAdd it yourself:\n  %s\n", err, strings.Join(now, "\n  "))
			break
		}
		if _, err := oam.ParseClusterProfile(changed); err != nil {
			printf(s.out, "refused: %v\n", refusedProfile(s.name, changed, err))
			continue
		}
		s.data = changed
		answer.fixes, answer.was, answer.now = fixes, was, now
		s.applied = append(s.applied, answer)
		break
	}
	answer.done = true
	return nil
}

// showExamples prints the "#" lines that are the user's to write.
func (s *tuneSession) showExamples(fixes []oam.ProfileFix) {
	was, _ := s.lines(fixes)
	printf(s.out, "\n")
	for i, fix := range fixes {
		printf(s.out, "  line %d: %s\n", fix.Line, was[i])
	}
	printf(s.out, "  An example is not taken as it is: write your own value there and remove the \"#\".\n")
}

// pick asks which of choices to take, and returns none for a skip.
func (s *tuneSession) pick(choices [][]oam.ProfileFix) ([]oam.ProfileFix, error) {
	printf(s.out, "\n")
	keys := []string{"s"}
	for i, fixes := range choices {
		last := fixes[len(fixes)-1]
		_, now := s.lines(fixes)
		note := s.className(last.Path)
		if last.When != "" {
			note = "if " + last.When
		}
		if note != "" {
			note = "   (" + note + ")"
		}
		keys = append(keys, strconv.Itoa(i+1))
		printf(s.out, "  %d  line %d: %s%s\n", i+1, last.Line, now[len(now)-1], note)
	}
	key, err := s.choose("[1-"+strconv.Itoa(len(choices))+"] pick  [s] skip  [q] quit", keys...)
	if err != nil || key == "s" {
		return nil, err
	}
	i, err := strconv.Atoi(key)
	if err != nil {
		return nil, errors.Wrap(err, "reading the choice")
	}
	return choices[i-1], nil
}

// className is the kind and name of the class at path, and "" for another path.
func (s *tuneSession) className(path string) string {
	index, ok := strings.CutPrefix(path, "spec.classes[")
	i, err := strconv.Atoi(strings.TrimSuffix(index, "]"))
	profile, parseErr := oam.ParseClusterProfile(s.data)
	if !ok || err != nil || parseErr != nil || i >= len(profile.Spec.Classes) {
		return ""
	}
	class := profile.Spec.Classes[i]
	return class.Type[strings.LastIndex(class.Type, "/")+1:] + " " + class.Name
}

// lines are the lines of fixes as they are and with their "#" removed.
func (s *tuneSession) lines(fixes []oam.ProfileFix) (was, now []string) {
	text := strings.Split(string(s.data), "\n")
	for _, fix := range fixes {
		line := strings.TrimSpace(text[fix.Line-1])
		was = append(was, line)
		now = append(now, strings.TrimSpace(strings.Replace(line, "#", "", 1)))
	}
	return was, now
}

// summary prints what changed and what was skipped, and returns the numbers the
// user can take up again.
func (s *tuneSession) summary(points []oam.ProfileOpenPoint, questions []tuneQuestion) []int {
	var listed []int
	if len(s.applied) > 0 {
		printf(s.out, "\nChanges\n")
		for _, a := range s.answers {
			if a.fixes == nil {
				continue
			}
			listed = append(listed, a.number)
			printf(s.out, "  %-2d %s\n", a.number, a.subject)
			for i := range a.was {
				printf(s.out, "     - %s\n     + %s\n", a.was[i], a.now[i])
			}
		}
	}
	var skipped []*tuneAnswer
	for _, a := range s.answers {
		// A skipped entry that a later change settled is not listed.
		if a.fixes == nil && slices.ContainsFunc(questions, func(q tuneQuestion) bool { return q.key == a.key }) {
			skipped = append(skipped, a)
		}
	}
	if len(skipped) > 0 {
		printf(s.out, "\nSkipped\n")
		for _, a := range skipped {
			listed = append(listed, a.number)
			printf(s.out, "  %-2d %s\n", a.number, a.label)
		}
	}
	if slices.ContainsFunc(points, func(p oam.ProfileOpenPoint) bool {
		sets, _ := p.Switches()
		return p.NotOffered && len(sets) == 0
	}) {
		printf(s.out, "\nAlso not in this file, fine if the cluster has none: \"kurel profile check %s\" lists it.\n", s.path)
	}
	slices.Sort(listed)
	return listed
}

// The answers to the last question that are not a number of an entry.
const (
	writeYes = 0
	writeNo  = -1
)

// spans writes sorted numbers as their runs, as "1-3, 5".
func spans(numbers []int) string {
	var runs []string
	for i := 0; i < len(numbers); {
		last := i
		for last+1 < len(numbers) && numbers[last+1] == numbers[last]+1 {
			last++
		}
		run := strconv.Itoa(numbers[i])
		if last > i {
			run += "-" + strconv.Itoa(numbers[last])
		}
		runs = append(runs, run)
		i = last + 1
	}
	return strings.Join(runs, ", ")
}

// confirm asks whether to write the file, or which of listed to change.
func (s *tuneSession) confirm(listed []int) (int, error) {
	prompt := "\nWrite " + s.name + "? [y] yes  [n] no  [" + spans(listed) + "] change that one"
	for {
		answer, err := s.read(prompt)
		switch {
		case err != nil:
			return writeNo, err
		case answer == "y":
			return writeYes, nil
		case answer == "n" || answer == "q":
			return writeNo, nil
		}
		if number, err := strconv.Atoi(answer); err == nil && slices.Contains(listed, number) {
			return number, nil
		}
	}
}

// takeBack makes answer open again. A change stays where the file without it is
// not one a build takes, or where another change stands on it.
func (s *tuneSession) takeBack(answer *tuneAnswer) {
	if answer.fixes == nil {
		answer.done = false
		return
	}
	data := s.original
	var kept []*tuneAnswer
	for _, a := range s.applied {
		if a == answer {
			continue
		}
		changed, err := oam.SwitchOnProfile(data, a.fixes)
		if err != nil {
			printf(s.out, "\nnot taken back: change %d needs %d, so take %d back first.\n", a.number, answer.number, a.number)
			return
		}
		data, kept = changed, append(kept, a)
	}
	if _, err := oam.ParseClusterProfile(data); err != nil {
		printf(s.out, "\nnot taken back: without change %d the file is refused: %v\n", answer.number, refusedProfile(s.name, data, err))
		return
	}
	s.data, s.applied = data, kept
	// It is no change now, also where the question for it does not come back.
	answer.done, answer.fixes, answer.was, answer.now = false, nil, nil, nil
}

// replaceFile writes data in place of the file at target, which path must still
// name and which must still hold original. The file keeps its owner, group and
// permissions, or is not written.
func replaceFile(path, target string, original, data []byte) (err error) {
	info, err := os.Stat(target)
	if err != nil {
		return errors.Wrapf(err, "reading %q", path)
	}
	file, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".*")
	if err != nil {
		return errors.Wrapf(err, "writing %q", path)
	}
	defer func() {
		// The temporary file goes; what failed is what the user is told.
		if err != nil {
			_ = os.Remove(file.Name())
		}
	}()
	_, err = file.Write(data)
	// The owner first: a change of owner clears the set-ID bits.
	if err == nil {
		err = keepOwner(file, info)
	}
	if err == nil {
		err = file.Chmod(info.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky))
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return errors.Wrapf(err, "writing %q", path)
	}

	// Looked at last, so that little can happen between this and the rename.
	named, err := filepath.EvalSymlinks(path)
	if err != nil {
		return errors.Wrapf(err, "resolving %q", path)
	}
	if named != target {
		return changedError(path)
	}
	// A rename over a file needs no right to write it, so ask for that right.
	writable, err := os.OpenFile(target, os.O_WRONLY, 0)
	if err != nil {
		return errors.Wrapf(err, "writing %q", path)
	}
	if err := writable.Close(); err != nil {
		return errors.Wrapf(err, "writing %q", path)
	}
	now, err := os.ReadFile(target)
	if err != nil {
		return errors.Wrapf(err, "reading %q", path)
	}
	if !bytes.Equal(now, original) {
		return changedError(path)
	}
	if err := os.Rename(file.Name(), target); err != nil {
		return errors.Wrapf(err, "writing %q", path)
	}
	return nil
}

func changedError(path string) error {
	return errors.Errorf("%q changed since it was read: nothing written", path)
}
