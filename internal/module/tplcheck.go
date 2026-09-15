package module

import (
	"fmt"
	"text/template"
	"text/template/parse"
)

// checkTemplateTree refuses every prompt-template construct that can COMPUTE:
// function calls, variables, and nested templates. A prompt may only reference
// fields — {{.Params.x}}, {{.Feeds.diff}}, {{.Refs.from}} — inside if/range/with.
//
// Why a parse-tree allowlist rather than trusting Render's boundedWriter:
// text/template is a small programming language, and its work happens BEFORE
// anything reaches the writer. `printf` builds its result in memory — a
// 700-byte per-project template doubling a feed sixteen times allocated
// 412 MiB during Execute with zero bytes written (measured), ten
// more lines is 64 GiB and the app is gone, orphaning billed agent children in
// their own process groups. A recursive {{define}}/{{template}} pins a CPU for
// hours, and Render takes no ctx, so Cancel and the run clock cannot stop it.
// Both were reachable from Generate, Dry run and the one-click Validate custom
// modules command, which renders every repo spec with no acknowledgement
// (docs/invariants/08). The 33 shipped specs use nothing but field references
// and control blocks (specs_test.go renders them all), so nothing shipped
// loses expressiveness; a per-project spec that needs a computed prompt has
// no legitimate reason to — the feeds and params ARE the computation.
//
// Applied at parseSpec (so the loader skips the spec and Validate names it)
// and again in Render as defence in depth.
func checkTemplateTree(tpl *template.Template) error {
	// Templates() lists the main template plus every {{define}}/{{block}}.
	if n := len(tpl.Templates()); n > 1 {
		return fmt.Errorf("defines %d nested template(s) ({{define}}/{{block}}), which a prompt may not: a prompt only references fields", n-1)
	}
	if tpl.Tree == nil {
		return nil
	}
	return checkTemplateNode(tpl.Tree.Root)
}

func checkTemplateNode(n parse.Node) error {
	switch x := n.(type) {
	case nil:
		return nil
	case *parse.ListNode:
		if x == nil {
			return nil
		}
		for _, c := range x.Nodes {
			if err := checkTemplateNode(c); err != nil {
				return err
			}
		}
		return nil
	case *parse.TextNode, *parse.CommentNode, *parse.BreakNode, *parse.ContinueNode:
		return nil
	case *parse.ActionNode:
		return checkTemplatePipe(x.Pipe)
	case *parse.IfNode:
		return checkTemplateBranch(&x.BranchNode)
	case *parse.RangeNode:
		return checkTemplateBranch(&x.BranchNode)
	case *parse.WithNode:
		return checkTemplateBranch(&x.BranchNode)
	case *parse.TemplateNode:
		return fmt.Errorf("{{template %q}} is not allowed in a prompt: a prompt only references fields", x.Name)
	default:
		return fmt.Errorf("unsupported template construct %T in a prompt: a prompt only references fields", n)
	}
}

func checkTemplateBranch(b *parse.BranchNode) error {
	if err := checkTemplatePipe(b.Pipe); err != nil {
		return err
	}
	if err := checkTemplateNode(b.List); err != nil {
		return err
	}
	if b.ElseList != nil {
		return checkTemplateNode(b.ElseList)
	}
	return nil
}

func checkTemplatePipe(p *parse.PipeNode) error {
	if p == nil {
		return nil
	}
	if len(p.Decl) > 0 {
		return fmt.Errorf("variable declarations ({{$x := …}}) are not allowed in a prompt: a prompt only references fields")
	}
	for _, cmd := range p.Cmds {
		for _, arg := range cmd.Args {
			if err := checkTemplateArg(arg); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkTemplateArg(a parse.Node) error {
	switch x := a.(type) {
	case *parse.FieldNode, *parse.DotNode, *parse.NilNode, *parse.BoolNode, *parse.NumberNode, *parse.StringNode:
		return nil
	case *parse.ChainNode:
		return checkTemplateArg(x.Node)
	case *parse.PipeNode:
		return checkTemplatePipe(x)
	case *parse.IdentifierNode:
		return fmt.Errorf("function %q is not allowed in a prompt: a prompt only references fields ({{.Params.x}}, {{.Feeds.diff}}) inside if/range/with", x.Ident)
	case *parse.VariableNode:
		return fmt.Errorf("variables (%s) are not allowed in a prompt: a prompt only references fields", x.String())
	default:
		return fmt.Errorf("unsupported template construct %T in a prompt: a prompt only references fields", a)
	}
}
