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
	"go.yaml.in/yaml/v3"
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
a single "#" for an entry, it shows that line before and after, and you accept,
edit or skip it. Where the file has no line, or calls the line an example, you
type the value, one line of YAML; for an example the value is always yours. Where
one of several lines is wanted, you pick it by its number. An entry the file does
not offer at all is asked only where it has a "#" line.

At the end it shows what changed and asks once whether to write the file. Until
then you can take a change back or take up a skipped entry. "q" goes straight
there once you accepted a change. Answering no, quitting before that, end of
input and an interrupt write nothing. Every byte you did not change stays as it
is, and the file keeps its owner, group and file mode, or it is not written. A
file with a line that ends in anything but LF or CRLF is refused.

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

// errQuit is the "q" of a question, and errEnd the end of the input.
var (
	errQuit = errors.New("quit")
	errEnd  = errors.New("end of input")
)

// errSkip ends a question that the user skipped while writing a value.
var errSkip = errors.New("skip")

// tuneQuestion is one thing a run asks: an entry of the check, or one fact of it.
type tuneQuestion struct {
	key string
	// label names it in the list of skipped ones.
	label string
	point oam.ProfileOpenPoint
	// choices are the ways to settle it, of which one is taken.
	choices [][]oam.ProfileFix
}

// tuneQuestions are what points ask, in their order. An entry the file does not
// offer is asked only where it has a "#" line.
func tuneQuestions(points []oam.ProfileOpenPoint) []tuneQuestion {
	var questions []tuneQuestion
	for _, p := range points {
		sets, separate := p.Switches()
		switch {
		case p.NotOffered:
			if len(sets) == 0 {
				continue
			}
		// An entry of the file is settled also where no "#" line states how.
		case !separate && (!p.AllFixes || len(sets) == 0):
			sets = nil
			for _, fix := range p.Fixes {
				sets = append(sets, []oam.ProfileFix{fix})
			}
		}
		if !separate {
			key := p.Subject + "\x00" + p.Missing
			for _, fix := range p.Fixes {
				key += "\x00" + fix.Path
			}
			questions = append(questions, tuneQuestion{key: key, label: p.Subject + ": " + p.Missing, point: p, choices: sets})
			continue
		}
		// Each line is asked by itself.
		for _, set := range sets {
			fix := set[len(set)-1]
			label := fix.YAML
			// An example is not what the file says of the cluster.
			if needsValue(fix) {
				label, _ = fix.Key()
			}
			questions = append(questions, tuneQuestion{
				key: p.Subject + "\x00" + fix.YAML, label: p.Subject + ": " + label, point: p, choices: [][]oam.ProfileFix{set},
			})
		}
	}
	return questions
}

// needsValue says whether fix holds a value that is the user's to write: an
// example, or one that no line of the file states.
func needsValue(fix oam.ProfileFix) bool {
	return (fix.Example || fix.Line == 0 && !fix.Exact) && fix.TakesValue()
}

// tuneAnswer is a question that was asked. Its number is its place among them.
type tuneAnswer struct {
	number  int
	key     string
	subject string
	missing string
	label   string
	// done is unset where the user takes the answer back.
	done bool
	// fixes are what was written, and none for a skip. edits are where it stands
	// in the file now.
	fixes []oam.ProfileFix
	edits []oam.ProfileEdit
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
	// quit is set where "q" ended the questions: after it only what the user
	// takes up again is asked.
	quit bool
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
	case errors.Is(err, errQuit), errors.Is(err, errEnd):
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
			if next == nil && (answer == nil && !s.quit || answer != nil && !answer.done) {
				next = &questions[i]
			}
		}
		if next != nil {
			err := s.ask(*next, len(s.answers)+unasked)
			switch {
			// What was accepted is not lost by "q": it goes to the last question.
			case errors.Is(err, errQuit) && len(s.applied) > 0:
				s.quit = true
				s.answered(next.key).done = true
			case err != nil:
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

// read prints prompt and returns the line the user types. A question that did
// not reach the user is not answered.
func (s *tuneSession) read(prompt string) (string, error) {
	if _, err := io.WriteString(s.out, prompt+" > "); err != nil {
		return "", errors.Wrap(err, "asking")
	}
	line, err := s.in.ReadString('\n')
	switch {
	case errors.Is(err, io.EOF):
		return "", errEnd
	case err != nil:
		return "", errors.Wrap(err, "reading the answer")
	}
	return trimLine(line), nil
}

// trimLine is line without what YAML takes for space around it. A no-break space
// is a part of a value.
func trimLine(line string) string { return strings.Trim(line, " \t\r\n") }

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
		printf(s.out, "Answer %s or q.\n", strings.Join(keys, ", "))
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
	answer.subject, answer.missing, answer.label = p.Subject, p.Missing, q.label
	answer.fixes, answer.edits = nil, nil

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

	fixes := q.choices[0]
	if len(q.choices) > 1 {
		var err error
		if fixes, err = s.pick(q.choices); err != nil || fixes == nil {
			answer.done = err == nil
			return err
		}
	}
	err := s.settle(answer, fixes)
	if errors.Is(err, errSkip) {
		err = nil
	}
	answer.done = err == nil
	return err
}

// settle asks about the fixes of one choice until they are written, left to the
// user or skipped.
func (s *tuneSession) settle(answer *tuneAnswer, fixes []oam.ProfileFix) error {
	if slices.ContainsFunc(fixes, needsValue) {
		printf(s.out, "\n")
		// The other values of the choice are typed too: they may not fit.
		for _, fix := range fixes {
			if fix.Line > 0 && fix.TakesValue() {
				printf(s.out, "  line %d: %s\n", fix.Line, s.line(fix.Line))
			}
		}
		if slices.ContainsFunc(fixes, func(fix oam.ProfileFix) bool { return fix.Example }) {
			printf(s.out, "  An example is not taken as it is: write your own value.\n")
		}
		return s.typeValues(answer, fixes)
	}

	was, now := s.preview(fixes)
	printf(s.out, "\n")
	printChange(s.out, "  ", was, now)
	for {
		key, err := s.choose("[y] accept  [e] edit  [s] skip  [q] quit", "y", "e", "s")
		switch {
		case err != nil:
			return err
		case key == "s":
			return errSkip
		case key == "e":
			return s.typeValues(answer, fixes)
		}
		err = s.apply(answer, fixes, false)
		var refused refusedValue
		switch {
		case err == nil:
			return nil
		case errors.As(err, &refused):
			printf(s.out, "refused: %v\n", refused.err)
		default:
			printf(s.out, "not done: %v\nAdd it yourself:\n  %s\n", err, strings.Join(now, "\n  "))
			return nil
		}
	}
}

// typeValues asks for the value of each of fixes that holds one, until what they
// make of the file is taken, or left to the user.
func (s *tuneSession) typeValues(answer *tuneAnswer, fixes []oam.ProfileFix) error {
	printf(s.out, "your value, or [s] skip  [q] quit\n")
	for {
		written := slices.Clone(fixes)
		for i, fix := range written {
			if !fix.TakesValue() {
				continue
			}
			name, item := fix.Key()
			if item {
				name += " entry"
			}
			value, err := s.value(name)
			if err != nil {
				return err
			}
			written[i] = fix.With(value)
		}
		err := s.apply(answer, written, true)
		switch {
		case err == nil:
			_, now := changedLines(s.data, answer.edits)
			printChange(s.out, "  ", nil, now)
			return nil
		case errors.Is(err, oam.ErrProfileByHand):
			_, now := s.preview(written)
			printf(s.out, "not done: %v\nAdd it yourself:\n  %s\n", err, strings.Join(now, "\n  "))
			return nil
		}
		if takes := wrongForm(fixes, written, err); takes != "" {
			printf(s.out, "refused: %s\n", takes)
			continue
		}
		printf(s.out, "refused: %v\n", err)
	}
}

// wrongForm is what to say where a typed value is not of the form its field
// takes, in place of what the decoder says, and "" where err is about something
// else. written are offered with the typed values.
func wrongForm(offered, written []oam.ProfileFix, err error) string {
	var typed, misformed []int
	for i := range offered {
		if offered[i].YAML == written[i].YAML {
			continue
		}
		typed = append(typed, i)
		got, want := valueNode(written[i]), valueNode(offered[i])
		name, _ := offered[i].Key()
		if got == nil || want != nil && (got.Kind != want.Kind || want.ShortTag() == "!!bool" && got.ShortTag() != "!!bool" ||
			name == "default" && got.ShortTag() == "!!null") {
			misformed = append(misformed, i)
		}
	}
	// A list of the wrong entries is of the wrong form only the decoder sees.
	if len(misformed) == 0 && len(typed) == 1 && strings.Contains(err.Error(), "cannot unmarshal") {
		misformed = typed
	}
	if len(misformed) == 0 {
		return ""
	}
	fix := offered[misformed[0]]
	want := valueNode(fix)
	if want == nil {
		return ""
	}
	name, item := fix.Key()
	example := strings.TrimPrefix(fix.YAML, name+": ")
	if item {
		name += " entry"
		example = strings.TrimPrefix(fix.YAML, "- ")
	}
	switch {
	// "default" is a boolean also where its line says it as "yes".
	case name == "default" || want.ShortTag() == "!!bool":
		return name + " takes true or false"
	case want.Kind == yaml.SequenceNode:
		return name + " takes a list, such as " + example
	case want.Kind == yaml.MappingNode:
		return name + " takes a mapping, such as " + example
	}
	return name + " takes text, such as " + example
}

// valueNode is the value that fix writes, and nil where it does not parse.
func valueNode(fix oam.ProfileFix) *yaml.Node {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(fix.YAML), &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	// The value of the one key, or the one entry of a list.
	node := doc.Content[0]
	if len(node.Content) == 0 {
		return nil
	}
	return node.Content[len(node.Content)-1]
}

// value asks for the value of name, until the answer is one. "s" skips and "q"
// quits.
func (s *tuneSession) value(name string) (string, error) {
	for {
		answer, err := s.read(name)
		switch {
		case err != nil:
			return "", err
		case answer == "q":
			return "", errQuit
		case answer == "s":
			return "", errSkip
		// A habit from the other questions is no value.
		case answer == "y" || answer == "n" || answer == "e":
			printf(s.out, "%q is no value here: type the value itself, or s or q.\n", answer)
		case answer != "":
			return answer, nil
		}
	}
}

// refusedValue is a file with a fix written that no build takes.
type refusedValue struct{ err error }

func (r refusedValue) Error() string { return r.err.Error() }

// apply writes fixes into the text the run holds, where a build takes the result.
// A typed value also has to settle what it was asked for.
func (s *tuneSession) apply(answer *tuneAnswer, fixes []oam.ProfileFix, typed bool) error {
	changed, edits, err := oam.WriteProfileFixes(s.data, fixes)
	if err != nil {
		return err
	}
	if _, err := oam.ParseClusterProfile(changed); err != nil {
		return refusedValue{refusedProfile(s.name, changed, err)}
	}
	if typed {
		points, err := oam.OpenProfilePoints(changed)
		if err != nil {
			return refusedValue{refusedProfile(s.name, changed, err)}
		}
		before, err := oam.OpenProfilePoints(s.data)
		if err != nil {
			return refusedProfile(s.name, s.data, err)
		}
		// By what is missing, not by the question: a value can move where the
		// same point is then fixed. Two classes can have one name, so the points
		// of the subject are counted.
		if openCount(points, answer) >= openCount(before, answer) {
			return refusedValue{errors.New("that leaves the point open")}
		}
	}
	// A line that was added moves the ones below it.
	for _, edit := range edits {
		if !edit.Added {
			continue
		}
		for _, a := range s.applied {
			for i := range a.edits {
				if a.edits[i].Line >= edit.Line {
					a.edits[i].Line++
				}
			}
		}
	}
	s.data = changed
	answer.fixes, answer.edits = fixes, edits
	s.applied = append(s.applied, answer)
	return nil
}

// openCount is the number of points of the subject of answer that miss what it
// was asked for.
func openCount(points []oam.ProfileOpenPoint, answer *tuneAnswer) int {
	n := 0
	for _, p := range points {
		if p.Subject == answer.subject && p.Missing == answer.missing {
			n++
		}
	}
	return n
}

// preview is the lines that writing fixes would change, and where they cannot be
// written, what they would write.
func (s *tuneSession) preview(fixes []oam.ProfileFix) (was, now []string) {
	changed, edits, err := oam.WriteProfileFixes(s.data, fixes)
	if err != nil {
		for _, fix := range fixes {
			now = append(now, fix.YAML)
		}
		return nil, now
	}
	return changedLines(changed, edits)
}

// changedLines are the lines of edits as they were and as data holds them.
func changedLines(data []byte, edits []oam.ProfileEdit) (was, now []string) {
	lines := strings.Split(string(data), "\n")
	for _, edit := range edits {
		before, after := trimLine(edit.Was), trimLine(lines[edit.Line-1])
		// A line that only got a line end is no change to show.
		if !edit.Added && before == after {
			continue
		}
		if !edit.Added {
			was = append(was, before)
		}
		now = append(now, after)
	}
	return was, now
}

// printChange prints the lines that go and the lines that come.
func printChange(out io.Writer, indent string, was, now []string) {
	for _, line := range was {
		printf(out, "%s- %s\n", indent, line)
	}
	for _, line := range now {
		printf(out, "%s+ %s\n", indent, line)
	}
}

// line is line number of the text the run holds, without its indent.
func (s *tuneSession) line(number int) string {
	return trimLine(strings.Split(string(s.data), "\n")[number-1])
}

// pick asks which of choices to take, and returns none for a skip.
func (s *tuneSession) pick(choices [][]oam.ProfileFix) ([]oam.ProfileFix, error) {
	printf(s.out, "\n")
	var keys []string
	for i, fixes := range choices {
		last := fixes[len(fixes)-1]
		note := s.className(last.Path)
		if last.When != "" {
			note = "if " + last.When
		}
		if last.Example {
			note += ", an example"
		}
		if note != "" {
			note = "   (" + strings.TrimPrefix(note, ", ") + ")"
		}
		text := last.YAML
		if last.Line > 0 {
			text = "line " + strconv.Itoa(last.Line) + ": " + text
		}
		keys = append(keys, strconv.Itoa(i+1))
		printf(s.out, "  %d  %s%s\n", i+1, text, note)
	}
	key, err := s.choose("[1-"+strconv.Itoa(len(choices))+"] pick  [s] skip  [q] quit", append(keys, "s")...)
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
			// From the text as it stands: a later answer can have written a
			// line of this one again.
			was, now := changedLines(s.data, a.edits)
			printChange(s.out, "     ", was, now)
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
		printf(s.out, "Answer y, n or a listed number.\n")
	}
}

// takeBack makes answer open again. A change stays where the file without it is
// not one a build takes, or where another change stands on it.
func (s *tuneSession) takeBack(answer *tuneAnswer) {
	if answer.fixes == nil {
		answer.done = false
		return
	}
	at := slices.Index(s.applied, answer)
	later := s.applied[at+1:]
	// A later change of the same line stands on this one.
	for _, a := range later {
		if sharesALine(a.edits, answer.edits) {
			s.needs(a, answer)
			return
		}
	}
	data, err := oam.UndoProfileFixes(s.data, answer.fixes, answer.edits)
	if err != nil {
		if len(later) == 0 {
			printf(s.out, "\nnot taken back: %v\n", err)
			return
		}
		s.needs(s.needing(answer, later), answer)
		return
	}
	if _, err := oam.ParseClusterProfile(data); err != nil {
		printf(s.out, "\nnot taken back: without change %d the file is refused: %v\n", answer.number, refusedProfile(s.name, data, err))
		return
	}
	s.data = data
	s.applied = slices.Delete(s.applied, at, at+1)
	// A line that goes moves the ones below it. The lowest goes first: one
	// answer can have added two lines that follow each other.
	for _, edit := range slices.Backward(answer.edits) {
		if !edit.Added {
			continue
		}
		for _, a := range s.applied {
			for i := range a.edits {
				if a.edits[i].Line > edit.Line {
					a.edits[i].Line--
				}
			}
		}
	}
	// It is no change now, also where the question for it does not come back.
	answer.done, answer.fixes, answer.edits = false, nil, nil
}

// needs says that answer stays because later stands on it.
func (s *tuneSession) needs(later, answer *tuneAnswer) {
	printf(s.out, "\nnot taken back: change %d needs %d, so take %d back first.\n", later.number, answer.number, later.number)
}

// needing is the first of later that does not stand without answer, and the last
// one where each does.
func (s *tuneSession) needing(answer *tuneAnswer, later []*tuneAnswer) *tuneAnswer {
	for _, a := range later {
		without, err := oam.UndoProfileFixes(s.data, slices.Concat(answer.fixes, a.fixes), slices.Concat(answer.edits, a.edits))
		if err != nil {
			continue
		}
		// With a alone written again the file has to say what it said with it.
		if _, _, err := oam.WriteProfileFixes(without, a.fixes); err == nil {
			continue
		}
		return a
	}
	return later[len(later)-1]
}

// sharesALine says whether both wrote one line.
func sharesALine(a, b []oam.ProfileEdit) bool {
	return slices.ContainsFunc(a, func(one oam.ProfileEdit) bool {
		return slices.ContainsFunc(b, func(other oam.ProfileEdit) bool { return one.Line == other.Line })
	})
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
