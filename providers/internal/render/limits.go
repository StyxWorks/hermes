package render

import (
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"text/template"
	"text/template/parse"
	"time"
)

// MaxOutputSize is the maximum size, in bytes, of a rendered template.
const MaxOutputSize = 1 << 20

const (
	// maxValueSize bounds the string returned by one template function.
	maxValueSize = 1 << 20
	// maxTotalValueSize bounds the strings returned by all template
	// function calls of one render, added together.
	maxTotalValueSize = 8 << 20
	// maxSteps bounds the range iterations and template invocations of one
	// render, added together.
	maxSteps = 100_000
	// maxDepth bounds how deeply template invocations nest. Every level holds
	// its own variables and stack, so this stays well below maxSteps.
	maxDepth = 100
)

// Names of the check functions that instrument inserts. They are registered
// after parsing, so a template source cannot refer to them.
const (
	checkIteration = "_iteration"
	checkEnter     = "_enter"
	checkLeave     = "_leave"
	checkValue     = "_value"
	checkRange     = "_range"
)

var errTimeout = errors.New("template execution timed out")

// limits are the bounds applied to one render.
type limits struct {
	timeout                             time.Duration
	output, value, total, steps, nested int
}

var defaultLimits = limits{
	timeout: ExecTimeout,
	output:  MaxOutputSize,
	value:   maxValueSize,
	total:   maxTotalValueSize,
	steps:   maxSteps,
	nested:  maxDepth,
}

// budget tracks what one render has used of its limits.
type budget struct {
	limits
	deadline            time.Time
	usedTotal           int
	usedSteps, curDepth int
}

func (b *budget) checkTime() error {
	if !time.Now().Before(b.deadline) {
		return errTimeout
	}
	return nil
}

// iteration runs at the start of every range body. Like every check function it
// takes the source it stands for, which only error messages use.
func (b *budget) iteration(string) (string, error) {
	b.usedSteps++
	if b.usedSteps > b.steps {
		return "", fmt.Errorf("template execution exceeds maximum of %d steps", b.steps)
	}
	return "", b.checkTime()
}

// enter runs at the start of every template body.
func (b *budget) enter(source string) (string, error) {
	b.curDepth++
	if b.curDepth > b.nested {
		return "", fmt.Errorf("template nesting exceeds maximum depth of %d", b.nested)
	}
	return b.iteration(source)
}

// leave runs at the end of every template body.
func (b *budget) leave(string) string {
	b.curDepth--
	return ""
}

// dataResult runs on the result of a method or "call" on the template data, which
// the bounded functions do not build, and counts it against the budget.
func (b *budget) dataResult(_ string, v reflect.Value) (reflect.Value, error) {
	inner := v
	if inner.Kind() == reflect.Interface {
		inner = inner.Elem()
	}
	isString := inner.Kind() == reflect.String
	isBytes := inner.Kind() == reflect.Slice && inner.Type().Elem().Kind() == reflect.Uint8
	if !isString && !isBytes {
		return v, nil
	}
	if err := b.reserve(inner.Len()); err != nil {
		return v, err
	}
	b.usedTotal += inner.Len()
	return v, nil
}

// rangeable runs on the value of a range pipeline. Receiving from a channel
// can block forever, so channels are refused.
func rangeable(_ string, v reflect.Value) (reflect.Value, error) {
	inner := v
	for inner.Kind() == reflect.Interface || inner.Kind() == reflect.Pointer {
		inner = inner.Elem()
	}
	if inner.Kind() == reflect.Chan {
		return v, errors.New("range over a channel is not supported")
	}
	return v, nil
}

// instrument adds the budget checks to every template in tmpl: text/template
// has no way to cancel an execution, so the template checks itself.
func (b *budget) instrument(tmpl *template.Template) {
	tmpl.Funcs(template.FuncMap{
		checkIteration: b.iteration,
		checkEnter:     b.enter,
		checkLeave:     b.leave,
		checkValue:     b.dataResult,
		checkRange:     rangeable,
	})
	for _, t := range tmpl.Templates() {
		if t.Tree == nil || t.Root == nil {
			continue
		}
		instrumentList(t.Root)
		source := fmt.Sprintf("template %q", t.Name())
		nodes := append([]parse.Node{checkNode(checkEnter, source, t.Root.Pos)}, t.Root.Nodes...)
		t.Root.Nodes = append(nodes, checkNode(checkLeave, source, t.Root.Pos))
	}
}

// instrumentList adds the checks to list and everything below it.
func instrumentList(list *parse.ListNode) {
	if list == nil {
		return
	}
	for _, node := range list.Nodes {
		switch n := node.(type) {
		case *parse.ActionNode:
			instrumentPipe(n.Pipe)
		case *parse.TemplateNode:
			instrumentPipe(n.Pipe)
		case *parse.IfNode:
			instrumentBranch(&n.BranchNode)
		case *parse.WithNode:
			instrumentBranch(&n.BranchNode)
		case *parse.RangeNode:
			source, pos := lastArg(n.Pipe.Cmds[len(n.Pipe.Cmds)-1])
			instrumentBranch(&n.BranchNode)
			n.Pipe.Cmds = append(n.Pipe.Cmds, command(checkRange, source, pos))
			n.List.Nodes = append([]parse.Node{checkNode(checkIteration, source, pos)}, n.List.Nodes...)
		}
	}
}

func instrumentBranch(b *parse.BranchNode) {
	instrumentPipe(b.Pipe)
	instrumentList(b.List)
	instrumentList(b.ElseList)
}

// instrumentPipe pipes the result of every method and "call" command in pipe,
// including those in nested pipelines, through the value check.
func instrumentPipe(pipe *parse.PipeNode) {
	if pipe == nil {
		return
	}
	cmds := make([]*parse.CommandNode, 0, len(pipe.Cmds))
	for i, cmd := range pipe.Cmds {
		var check *parse.CommandNode
		if callsData(cmd, i > 0) {
			source, pos := lastArg(cmd) // read before the arguments are changed
			check = command(checkValue, source, pos)
		}
		for _, arg := range cmd.Args {
			instrumentArg(arg)
		}
		cmds = append(cmds, cmd)
		if check != nil {
			cmds = append(cmds, check)
		}
	}
	pipe.Cmds = cmds
}

func instrumentArg(node parse.Node) {
	switch n := node.(type) {
	case *parse.PipeNode:
		instrumentPipe(n)
	case *parse.ChainNode:
		instrumentArg(n.Node)
	}
}

// callsData reports whether cmd passes arguments to a method, or is a "call".
// piped says that the previous command's result is one of the arguments.
func callsData(cmd *parse.CommandNode, piped bool) bool {
	hasArgs := piped || len(cmd.Args) > 1
	switch first := cmd.Args[0].(type) {
	case *parse.IdentifierNode:
		return first.Ident == "call"
	case *parse.FieldNode, *parse.ChainNode:
		return hasArgs
	case *parse.VariableNode:
		return hasArgs && len(first.Ident) > 1
	}
	return false
}

// lastArg returns the source and position of cmd's last argument: the place
// text/template names in an error that follows the command.
func lastArg(cmd *parse.CommandNode) (string, parse.Pos) {
	last := cmd.Args[len(cmd.Args)-1]
	return last.String(), last.Position()
}

// sourceEnd ends the source text carried by an inserted command, so that
// hideChecks can find it.
const sourceEnd = "\x00"

// command returns the command that calls the check function name. Its argument
// prints as source, so text/template reports that source for an error that
// follows the check.
func command(name, source string, pos parse.Pos) *parse.CommandNode {
	return &parse.CommandNode{
		NodeType: parse.NodeCommand,
		Pos:      pos,
		Args: []parse.Node{
			parse.NewIdentifier(name).SetPos(pos),
			&parse.StringNode{NodeType: parse.NodeString, Pos: pos, Quoted: source + sourceEnd},
		},
	}
}

// checkNode returns the action that runs the check function name. The functions
// used this way return "", so the action adds nothing to the output.
func checkNode(name, source string, pos parse.Pos) parse.Node {
	return &parse.ActionNode{
		NodeType: parse.NodeAction,
		Pos:      pos,
		Pipe: &parse.PipeNode{
			NodeType: parse.NodePipe,
			Pos:      pos,
			Cmds:     []*parse.CommandNode{command(name, source, pos)},
		},
	}
}

// hiddenError is an execution error worded without the inserted commands.
type hiddenError struct {
	message string
	err     error
}

func (e *hiddenError) Error() string { return e.message }

func (e *hiddenError) Unwrap() error { return e.err }

// hideChecks takes the inserted commands out of an execution error's message.
// It rewrites only what text/template writes from template nodes, so a value
// quoted in the message stays as it is, and it reads the message once.
func hideChecks(err error) error {
	var out strings.Builder
	rest := err.Error()
	rest = rest[unmark(&out, rest, ">"):] // up to the end of "at <node"

	// An error returned by a check itself: leave out that one was called.
	if after, found := strings.CutPrefix(rest, ">: error calling _"); found {
		_, detail, _ := strings.Cut(after, ": ")
		rest = ">: " + detail
	}
	// Two of text/template's messages write a node a second time.
	for _, again := range []struct{ prefix, end string }{
		{">: can't print ", " of type "},
		{">: can't give argument to non-function ", ""},
	} {
		if after, found := strings.CutPrefix(rest, again.prefix); found {
			out.WriteString(again.prefix)
			rest = after[unmark(&out, after, again.end):]
		}
	}
	out.WriteString(rest)
	return &hiddenError{out.String(), err}
}

// unmark writes to out the node text at the start of text, without the inserted
// commands, and returns how much of text it read. The node text ends before the
// first end outside quotes, or with text if end is empty. Template source has no
// unquoted name starting with "_", so each one marks an inserted command. A
// command with no sourceEnd after it is kept as it is.
func unmark(out *strings.Builder, text, end string) int {
	dropped := -1 // where the appended command being left out starts
	i := 0
	for i < len(text) && (end == "" || !strings.HasPrefix(text[i:], end)) {
		n := 1
		switch c := text[i]; {
		case c == sourceEnd[0]:
			dropped = -1
			i++
			continue
		case c == '"' || c == '\'' || c == '`':
			if quoted, err := strconv.QuotedPrefix(text[i:]); err == nil {
				n = len(quoted)
			}
		case dropped < 0 && strings.HasPrefix(text[i:], " | _"):
			dropped = i
		case dropped < 0 && strings.HasPrefix(text[i:], "<_"):
			// The check is all of the node: drop its name and keep the source.
			if space := strings.IndexByte(text[i:], ' '); space > 0 {
				out.WriteByte('<')
				i += space + 1
				continue
			}
		}
		if dropped < 0 {
			out.WriteString(text[i : i+n])
		}
		i += n
	}
	if dropped >= 0 {
		out.WriteString(text[dropped:i])
	}
	return i
}
