package lang

// Port of parser/expressions.ts: a Pratt parser (language.md section 1.5).

const (
	precTernary = 1
	precOr      = 2
	precAnd     = 3
	precEq      = 4
	precCmp     = 5
	precAdd     = 6
	precMul     = 7
	precUnary   = 8
	precMember  = 9
)

type exprParser struct {
	toks []token
	pos  int
}

func parseExpression(toks []token) *Node {
	p := &exprParser{toks: toks}
	return p.parseExpr(0)
}

func (p *exprParser) cur() token {
	if p.pos < len(p.toks) {
		return p.toks[p.pos]
	}
	return token{t: tEOF}
}

func (p *exprParser) peekKind(off int) (tokKind, bool) {
	if p.pos+off < len(p.toks) {
		return p.toks[p.pos+off].t, true
	}
	return 0, false
}

func (p *exprParser) adv() token {
	t := p.cur()
	p.pos++
	return t
}

func (p *exprParser) eat(k tokKind) {
	if p.cur().t == k {
		p.pos++
	}
}

func infixPrec(t tokKind) int {
	switch t {
	case tQuestion:
		return precTernary
	case tOr:
		return precOr
	case tAnd:
		return precAnd
	case tEqEq, tNotEq:
		return precEq
	case tGreater, tLess, tGreaterEq, tLessEq:
		return precCmp
	case tPlus, tMinus:
		return precAdd
	case tStar, tSlash, tPercent:
		return precMul
	case tDot, tLBrack:
		return precMember
	}
	return 0
}

func (p *exprParser) parseExpr(minPrec int) *Node {
	left := p.parsePrefix()
	for infixPrec(p.cur().t) > minPrec {
		left = p.parseInfix(left)
	}
	return left
}

func (p *exprParser) parsePrefix() *Node {
	tok := p.cur()
	switch tok.t {
	case tStr:
		p.adv()
		return &Node{Kind: KStr, Str: tok.s}
	case tNum:
		p.adv()
		return &Node{Kind: KNum, Num: tok.n}
	case tTrue:
		p.adv()
		return &Node{Kind: KBool, Bool: true}
	case tFalse:
		p.adv()
		return &Node{Kind: KBool, Bool: false}
	case tNull:
		p.adv()
		return &Node{Kind: KNull}
	case tLBrack:
		return p.parseArr()
	case tLBrace:
		return p.parseObj()
	case tStateVar:
		p.adv()
		// `$var = expr` inside an expression is a binding assignment (section 1.5).
		if p.cur().t == tEquals {
			p.adv()
			return &Node{Kind: KAssign, Name: tok.s, Left: p.parseExpr(0)}
		}
		return &Node{Kind: KStateRef, Name: tok.s}
	case tType:
		// Built-ins need the @ prefix; only Action works with or without it (section 1.5).
		if k, ok := p.peekKind(1); ok && k == tLParen && (!isBuiltin(tok.s) || tok.s == "Action") {
			return p.parseComp()
		}
		p.adv()
		return &Node{Kind: KRef, Name: tok.s}
	case tBuiltinCall:
		if k, ok := p.peekKind(1); ok && k == tLParen {
			call := p.parseComp()
			if !isBuiltin(call.Name) {
				call.Fn = true
			}
			return call
		}
		p.adv()
		return &Node{Kind: KRef, Name: tok.s}
	case tIdent:
		p.adv()
		return &Node{Kind: KRef, Name: tok.s}
	case tNot:
		p.adv()
		return &Node{Kind: KUnaryOp, Op: "!", Left: p.parseExpr(precUnary)}
	case tMinus:
		p.adv()
		return &Node{Kind: KUnaryOp, Op: "-", Left: p.parseExpr(precUnary)}
	case tLParen:
		p.adv()
		inner := p.parseExpr(0)
		p.eat(tRParen)
		return inner
	}
	// Unknown token: skip it and read null.
	p.adv()
	return &Node{Kind: KNull}
}

func (p *exprParser) parseInfix(left *Node) *Node {
	tok := p.cur()
	bin := func(op string, prec int) *Node {
		p.adv()
		return &Node{Kind: KBinOp, Op: op, Left: left, Right: p.parseExpr(prec)}
	}
	switch tok.t {
	case tPlus:
		return bin("+", precAdd)
	case tMinus:
		return bin("-", precAdd)
	case tStar:
		return bin("*", precMul)
	case tSlash:
		return bin("/", precMul)
	case tPercent:
		return bin("%", precMul)
	case tEqEq:
		return bin("==", precEq)
	case tNotEq:
		return bin("!=", precEq)
	case tGreater:
		return bin(">", precCmp)
	case tLess:
		return bin("<", precCmp)
	case tGreaterEq:
		return bin(">=", precCmp)
	case tLessEq:
		return bin("<=", precCmp)
	case tAnd:
		return bin("&&", precAnd)
	case tOr:
		return bin("||", precOr)
	case tQuestion:
		p.adv()
		then := p.parseExpr(0)
		p.eat(tColon)
		els := p.parseExpr(0) // right-associative
		return &Node{Kind: KTernary, Cond: left, Then: then, Else: els}
	case tDot:
		p.adv()
		ft := p.cur()
		field := "?"
		switch ft.t {
		case tIdent, tType, tStr:
			field = ft.s
		case tNum:
			// A number after "." is a field name: m.0.1 reads the field "0.1".
			field = FormatNumber(ft.n)
		case tStateVar:
			field = ft.s[1:]
		}
		p.adv()
		return &Node{Kind: KMember, Left: left, Name: field}
	case tLBrack:
		p.adv()
		index := p.parseExpr(0)
		p.eat(tRBrack)
		return &Node{Kind: KIndex, Left: left, Right: index}
	}
	return left
}

func (p *exprParser) parseComp() *Node {
	name := p.cur().s
	p.adv()
	p.eat(tLParen)
	args := []*Node{}
	for p.cur().t != tRParen && p.cur().t != tEOF {
		args = append(args, p.parseExpr(0))
		if p.cur().t == tComma {
			p.adv()
		}
	}
	p.eat(tRParen)
	return &Node{Kind: KComp, Name: name, Args: args}
}

func (p *exprParser) parseArr() *Node {
	p.adv()
	els := []*Node{}
	for p.cur().t != tRBrack && p.cur().t != tEOF {
		els = append(els, p.parseExpr(0))
		if p.cur().t == tComma {
			p.adv()
		}
	}
	p.eat(tRBrack)
	return &Node{Kind: KArr, Args: els}
}

func (p *exprParser) parseObj() *Node {
	p.adv()
	entries := []ObjEntry{}
	for p.cur().t != tRBrace && p.cur().t != tEOF {
		kt := p.cur()
		key := "?"
		switch kt.t {
		case tIdent, tStr, tType:
			key = kt.s
		case tNum:
			key = FormatNumber(kt.n)
		case tStateVar:
			key = kt.s[1:]
		}
		p.adv()
		p.eat(tColon)
		entries = append(entries, ObjEntry{key, p.parseExpr(0)})
		if p.cur().t == tComma {
			p.adv()
		}
	}
	p.eat(tRBrace)
	return &Node{Kind: KObj, Entries: entries}
}
