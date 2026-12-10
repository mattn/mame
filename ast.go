package mame

type Expr interface{ exprNode() }
type Stmt interface{ stmtNode() }

type NumLit struct{ Value int }
type FloatLit struct{ Value float64 }
type StrLit struct{ Value string }
type ArgRef struct{ Index Expr }
type NargExpr struct{}
type VarRef struct{ Name string }
type BinOp struct {
	Op   TokenType
	L, R Expr
}
type UnaryOp struct {
	Op TokenType
	X  Expr
}
type CallExpr struct {
	Name string
	Args []Expr
	Line int
	Col  int
}
type ArrayLit struct {
	Elems []Expr
}
type IndexExpr struct {
	Target Expr
	Index  Expr
}

func (*NumLit) exprNode()    {}
func (*FloatLit) exprNode()  {}
func (*StrLit) exprNode()    {}
func (*ArgRef) exprNode()    {}
func (*NargExpr) exprNode()  {}
func (*VarRef) exprNode()    {}
func (*BinOp) exprNode()     {}
func (*UnaryOp) exprNode()   {}
func (*CallExpr) exprNode()  {}
func (*ArrayLit) exprNode()  {}
func (*IndexExpr) exprNode() {}

type AssignStmt struct {
	Name  string
	Value Expr
}
type IndexAssignStmt struct {
	Target Expr
	Index  Expr
	Op     TokenType // 0 for '=', or underlying BinOp token for compound assignment
	Value  Expr
}
type ExprStmt struct{ X Expr }
type IfStmt struct {
	Cond Expr
	Then []Stmt
	Else []Stmt
}
type WhileStmt struct {
	Cond Expr
	Body []Stmt
}
type ForStmt struct {
	Init Stmt
	Cond Expr
	Post Stmt
	Body []Stmt
}
type BreakStmt struct {
	Line int
	Col  int
}
type ContinueStmt struct {
	Line int
	Col  int
}
type ReturnStmt struct {
	Value Expr
	Line  int
	Col   int
}
type FuncDecl struct {
	Name   string
	Params []string
	Body   []Stmt
	Line   int
	Col    int
}

func (*AssignStmt) stmtNode()      {}
func (*IndexAssignStmt) stmtNode() {}
func (*ExprStmt) stmtNode()        {}
func (*IfStmt) stmtNode()       {}
func (*WhileStmt) stmtNode()    {}
func (*ForStmt) stmtNode()      {}
func (*BreakStmt) stmtNode()    {}
func (*ContinueStmt) stmtNode() {}
func (*ReturnStmt) stmtNode()   {}

type Program struct {
	Funcs []*FuncDecl
	Stmts []Stmt
}

func isBuiltinName(name string) bool {
	switch name {
	case "arg", "narg", "int", "float", "str", "len", "print", "println", "panic", "rand",
		"abs", "min", "max", "sqrt", "floor", "ceil",
		"substr", "index", "byte", "chr",
		"readline", "read_file", "write_file",
		"push", "pop", "array":
		return true
	}
	return false
}

// collectFuncLocals returns the ordered list of local variable names for fn
// (parameters first, followed by any variables assigned anywhere in fn.Body).
func collectFuncLocals(fn *FuncDecl) []string {
	seen := map[string]bool{}
	var order []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			order = append(order, name)
		}
	}
	for _, p := range fn.Params {
		add(p)
	}
	var walk func(stmts []Stmt)
	walk = func(stmts []Stmt) {
		for _, s := range stmts {
			switch s := s.(type) {
			case *AssignStmt:
				add(s.Name)
			case *IfStmt:
				walk(s.Then)
				walk(s.Else)
			case *WhileStmt:
				walk(s.Body)
			case *ForStmt:
				if s.Init != nil {
					walk([]Stmt{s.Init})
				}
				walk(s.Body)
				if s.Post != nil {
					walk([]Stmt{s.Post})
				}
			}
		}
	}
	walk(fn.Body)
	return order
}

func (c *Compiler) Parse() *Program {
	prog, err := c.ParseErr()
	if err != nil {
		panic(err.Error())
	}
	return prog
}

func (c *Compiler) ParseErr() (prog *Program, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ce, ok := r.(*CompileError); ok {
				err = ce
				return
			}
			panic(r)
		}
	}()
	c.tokenPos = 0
	c.usesArg = false
	c.usesStrToInt = false
	c.usesStrToFloat = false
	c.usesFloatToStr = false
	c.usesPrint = false
	c.usesPrintStr = false
	prog = &Program{}
	seenFuncs := map[string]bool{}
	for {
		for c.peek().Type == TOK_SEMI {
			c.consume(TOK_SEMI)
		}
		if c.peek().Type == TOK_EOF {
			break
		}
		if c.peek().Type == TOK_IDENT && c.peek().Name == "func" {
			fn := c.parseFuncDecl()
			if isBuiltinName(fn.Name) {
				c.errorAt(fn.Line, fn.Col, "cannot redefine builtin function: %s", fn.Name)
			}
			if seenFuncs[fn.Name] {
				c.errorAt(fn.Line, fn.Col, "duplicate function declaration: %s", fn.Name)
			}
			seenFuncs[fn.Name] = true
			prog.Funcs = append(prog.Funcs, fn)
			continue
		}
		prog.Stmts = append(prog.Stmts, c.parseStmt())
	}
	c.program = prog
	return prog, nil
}

func (c *Compiler) parseFuncDecl() *FuncDecl {
	c.consume(TOK_IDENT) // "func"
	nameTok := c.consume(TOK_IDENT)
	c.consume(TOK_LPAREN)
	var params []string
	seenParam := map[string]bool{}
	if c.peek().Type != TOK_RPAREN {
		ptok := c.consume(TOK_IDENT)
		params = append(params, ptok.Name)
		seenParam[ptok.Name] = true
		for c.peek().Type == TOK_COMMA {
			c.consume(TOK_COMMA)
			ptok := c.consume(TOK_IDENT)
			if seenParam[ptok.Name] {
				c.errorAt(ptok.Line, ptok.Col, "duplicate parameter name: %s", ptok.Name)
			}
			params = append(params, ptok.Name)
			seenParam[ptok.Name] = true
		}
	}
	c.consume(TOK_RPAREN)
	body := c.parseBlock()
	return &FuncDecl{Name: nameTok.Name, Params: params, Body: body, Line: nameTok.Line, Col: nameTok.Col}
}

func compoundAssignOp(t TokenType) (TokenType, bool) {
	switch t {
	case TOK_PLUS_ASSIGN:
		return TOK_PLUS, true
	case TOK_MINUS_ASSIGN:
		return TOK_MINUS, true
	case TOK_MUL_ASSIGN:
		return TOK_MUL, true
	case TOK_DIV_ASSIGN:
		return TOK_DIV, true
	case TOK_MOD_ASSIGN:
		return TOK_MOD, true
	case TOK_SHL_ASSIGN:
		return TOK_SHL, true
	case TOK_SHR_ASSIGN:
		return TOK_SHR, true
	case TOK_BITAND_ASSIGN:
		return TOK_BITAND, true
	case TOK_BITOR_ASSIGN:
		return TOK_BITOR, true
	case TOK_BITXOR_ASSIGN:
		return TOK_BITXOR, true
	}
	return 0, false
}

func (c *Compiler) parseSimpleStmt() Stmt {
	lhs := c.parseExpr()
	nextType := c.peek().Type
	if nextType == TOK_ASSIGN {
		tok := c.consume(TOK_ASSIGN)
		val := c.parseExpr()
		switch t := lhs.(type) {
		case *VarRef:
			return &AssignStmt{Name: t.Name, Value: val}
		case *IndexExpr:
			return &IndexAssignStmt{Target: t.Target, Index: t.Index, Value: val}
		default:
			c.errorAt(tok.Line, tok.Col, "invalid assignment target")
		}
	}
	if op, ok := compoundAssignOp(nextType); ok {
		tok := c.consume(nextType)
		val := c.parseExpr()
		switch t := lhs.(type) {
		case *VarRef:
			return &AssignStmt{
				Name:  t.Name,
				Value: &BinOp{Op: op, L: &VarRef{Name: t.Name}, R: val},
			}
		case *IndexExpr:
			return &IndexAssignStmt{Target: t.Target, Index: t.Index, Op: op, Value: val}
		default:
			c.errorAt(tok.Line, tok.Col, "invalid assignment target")
		}
	}
	return &ExprStmt{X: lhs}
}

func (c *Compiler) parseStmt() Stmt {
	if c.peek().Type == TOK_IDENT && c.peek().Name == "if" {
		return c.parseIf()
	}
	if c.peek().Type == TOK_IDENT && c.peek().Name == "while" {
		return c.parseWhile()
	}
	if c.peek().Type == TOK_IDENT && c.peek().Name == "for" {
		return c.parseFor()
	}
	if c.peek().Type == TOK_IDENT && c.peek().Name == "break" {
		tok := c.consume(TOK_IDENT)
		return &BreakStmt{Line: tok.Line, Col: tok.Col}
	}
	if c.peek().Type == TOK_IDENT && c.peek().Name == "continue" {
		tok := c.consume(TOK_IDENT)
		return &ContinueStmt{Line: tok.Line, Col: tok.Col}
	}
	if c.peek().Type == TOK_IDENT && c.peek().Name == "return" {
		tok := c.consume(TOK_IDENT)
		var val Expr
		next := c.peek().Type
		if next != TOK_SEMI && next != TOK_RBRACE && next != TOK_EOF {
			val = c.parseExpr()
		}
		return &ReturnStmt{Value: val, Line: tok.Line, Col: tok.Col}
	}
	return c.parseSimpleStmt()
}

func (c *Compiler) parseIf() *IfStmt {
	c.consume(TOK_IDENT)
	cond := c.parseExpr()
	then := c.parseBlock()
	saved := c.tokenPos
	for c.peek().Type == TOK_SEMI {
		c.consume(TOK_SEMI)
	}
	var els []Stmt
	if c.peek().Type == TOK_IDENT && c.peek().Name == "else" {
		c.consume(TOK_IDENT)
		if c.peek().Type == TOK_IDENT && c.peek().Name == "if" {
			els = []Stmt{c.parseIf()}
		} else {
			els = c.parseBlock()
		}
	} else {
		c.tokenPos = saved
	}
	return &IfStmt{Cond: cond, Then: then, Else: els}
}

func (c *Compiler) parseWhile() *WhileStmt {
	c.consume(TOK_IDENT)
	cond := c.parseExpr()
	body := c.parseBlock()
	return &WhileStmt{Cond: cond, Body: body}
}

func (c *Compiler) parseFor() *ForStmt {
	c.consume(TOK_IDENT)
	// Infinite loop: for { ... }
	if c.peek().Type == TOK_LBRACE {
		return &ForStmt{Body: c.parseBlock()}
	}
	var initStmt Stmt
	if c.peek().Type != TOK_SEMI {
		first := c.parseSimpleStmt()
		// Condition-only loop: for cond { ... }
		if c.peek().Type == TOK_LBRACE {
			es, ok := first.(*ExprStmt)
			if !ok {
				tok := c.peek()
				c.errorAt(tok.Line, tok.Col, "expected ';' after for init statement")
			}
			return &ForStmt{Cond: es.X, Body: c.parseBlock()}
		}
		initStmt = first
	}
	c.consume(TOK_SEMI)
	var cond Expr
	if c.peek().Type != TOK_SEMI {
		cond = c.parseExpr()
	}
	c.consume(TOK_SEMI)
	var post Stmt
	if c.peek().Type != TOK_LBRACE {
		post = c.parseSimpleStmt()
	}
	body := c.parseBlock()
	return &ForStmt{Init: initStmt, Cond: cond, Post: post, Body: body}
}

func (c *Compiler) parseBlock() []Stmt {
	c.consume(TOK_LBRACE)
	var stmts []Stmt
	for {
		for c.peek().Type == TOK_SEMI {
			c.consume(TOK_SEMI)
		}
		if c.peek().Type == TOK_RBRACE {
			break
		}
		stmts = append(stmts, c.parseStmt())
	}
	c.consume(TOK_RBRACE)
	return stmts
}

func (c *Compiler) parseExpr() Expr {
	return c.parseOr()
}

func (c *Compiler) parseOr() Expr {
	left := c.parseAnd()
	for c.peek().Type == TOK_OR {
		op := c.consume(TOK_OR).Type
		right := c.parseAnd()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseAnd() Expr {
	left := c.parseCmp()
	for c.peek().Type == TOK_AND {
		op := c.consume(TOK_AND).Type
		right := c.parseCmp()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseCmp() Expr {
	left := c.parseBitOr()
	for {
		t := c.peek().Type
		if t != TOK_EQ && t != TOK_NE && t != TOK_LT && t != TOK_LE && t != TOK_GT && t != TOK_GE {
			break
		}
		op := c.consume(t).Type
		right := c.parseBitOr()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseBitOr() Expr {
	left := c.parseBitXor()
	for c.peek().Type == TOK_BITOR {
		op := c.consume(TOK_BITOR).Type
		right := c.parseBitXor()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseBitXor() Expr {
	left := c.parseBitAnd()
	for c.peek().Type == TOK_BITXOR {
		op := c.consume(TOK_BITXOR).Type
		right := c.parseBitAnd()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseBitAnd() Expr {
	left := c.parseShift()
	for c.peek().Type == TOK_BITAND {
		op := c.consume(TOK_BITAND).Type
		right := c.parseShift()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseShift() Expr {
	left := c.parseSum()
	for c.peek().Type == TOK_SHL || c.peek().Type == TOK_SHR {
		op := c.consume(c.peek().Type).Type
		right := c.parseSum()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseSum() Expr {
	left := c.parseTerm()
	for c.peek().Type == TOK_PLUS || c.peek().Type == TOK_MINUS {
		op := c.consume(c.peek().Type).Type
		right := c.parseTerm()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseTerm() Expr {
	left := c.parseUnary()
	for c.peek().Type == TOK_MUL || c.peek().Type == TOK_DIV || c.peek().Type == TOK_MOD {
		op := c.consume(c.peek().Type).Type
		right := c.parseUnary()
		left = &BinOp{Op: op, L: left, R: right}
	}
	return left
}

func (c *Compiler) parseUnary() Expr {
	if c.peek().Type == TOK_PLUS {
		c.consume(TOK_PLUS)
		return c.parseUnary()
	}
	if c.peek().Type == TOK_NOT {
		c.consume(TOK_NOT)
		return &UnaryOp{Op: TOK_NOT, X: c.parseUnary()}
	}
	if c.peek().Type == TOK_BITNOT {
		c.consume(TOK_BITNOT)
		x := c.parseUnary()
		if v, ok := x.(*NumLit); ok {
			return &NumLit{Value: ^v.Value}
		}
		return &UnaryOp{Op: TOK_BITNOT, X: x}
	}
	if c.peek().Type == TOK_MINUS {
		c.consume(TOK_MINUS)
		x := c.parseUnary()
		switch v := x.(type) {
		case *NumLit:
			return &NumLit{Value: -v.Value}
		case *FloatLit:
			return &FloatLit{Value: -v.Value}
		}
		return &UnaryOp{Op: TOK_MINUS, X: x}
	}
	return c.parsePostfix()
}

func (c *Compiler) parsePostfix() Expr {
	e := c.parseFactor()
	for c.peek().Type == TOK_LBRACKET {
		c.consume(TOK_LBRACKET)
		idx := c.parseExpr()
		c.consume(TOK_RBRACKET)
		e = &IndexExpr{Target: e, Index: idx}
	}
	return e
}

func (c *Compiler) parseFactor() Expr {
	if c.peek().Type == TOK_LBRACKET {
		c.consume(TOK_LBRACKET)
		var elems []Expr
		if c.peek().Type != TOK_RBRACKET {
			elems = append(elems, c.parseExpr())
			for c.peek().Type == TOK_COMMA {
				c.consume(TOK_COMMA)
				if c.peek().Type == TOK_RBRACKET {
					break
				}
				elems = append(elems, c.parseExpr())
			}
		}
		c.consume(TOK_RBRACKET)
		return &ArrayLit{Elems: elems}
	}
	if c.peek().Type == TOK_NUM {
		return &NumLit{Value: c.consume(TOK_NUM).Value}
	}
	if c.peek().Type == TOK_FNUM {
		return &FloatLit{Value: c.consume(TOK_FNUM).Float}
	}
	if c.peek().Type == TOK_STRING {
		return &StrLit{Value: c.consume(TOK_STRING).Name}
	}
	if c.peek().Type == TOK_IDENT {
		tok := c.consume(TOK_IDENT)
		name := tok.Name
		if c.peek().Type == TOK_LPAREN {
			c.consume(TOK_LPAREN)
			var args []Expr
			if c.peek().Type != TOK_RPAREN {
				args = append(args, c.parseExpr())
				for c.peek().Type == TOK_COMMA {
					c.consume(TOK_COMMA)
					args = append(args, c.parseExpr())
				}
			}
			c.consume(TOK_RPAREN)
			if name == "arg" {
				if len(args) != 1 {
					c.errorAt(tok.Line, tok.Col, "arg takes 1 argument")
				}
				c.usesArg = true
				return &ArgRef{Index: args[0]}
			}
			if name == "narg" {
				if len(args) != 0 {
					c.errorAt(tok.Line, tok.Col, "narg takes no arguments")
				}
				c.usesArg = true
				return &NargExpr{}
			}
			if name == "int" {
				if len(args) != 1 {
					c.errorAt(tok.Line, tok.Col, "int takes 1 argument")
				}
				c.usesStrToInt = true
			}
			if name == "float" {
				if len(args) != 1 {
					c.errorAt(tok.Line, tok.Col, "float takes 1 argument")
				}
				c.usesStrToFloat = true
			}
			if name == "str" {
				if len(args) != 1 {
					c.errorAt(tok.Line, tok.Col, "str takes 1 argument")
				}
				c.usesIntToStr = true
				c.usesFloatToStr = true
			}
			if name == "print" || name == "println" {
				for _, a := range args {
					if _, ok := a.(*StrLit); ok {
						c.usesPrintStr = true
					} else {
						c.usesPrint = true
					}
				}
				if name == "println" {
					c.usesPrintStr = true
				}
			}
			return &CallExpr{Name: name, Args: args, Line: tok.Line, Col: tok.Col}
		}
		return &VarRef{Name: name}
	}
	if c.peek().Type == TOK_LPAREN {
		c.consume(TOK_LPAREN)
		e := c.parseExpr()
		c.consume(TOK_RPAREN)
		return e
	}
	tok := c.peek()
	c.errorAt(tok.Line, tok.Col, "unexpected token: %s", tok.Type)
	return nil
}
