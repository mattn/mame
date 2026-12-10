package mame

const (
	typeStaticUnknown = -1
	typeStaticUnset   = -2
)

// optimizeProgram returns a new Program with constant folding and dead-branch
// elimination applied. Expressions that can trap at runtime (e.g. division by
// zero, negative shift, invalid operand types) are intentionally left unfolded.
func optimizeProgram(p *Program) *Program {
	out := &Program{
		Funcs: make([]*FuncDecl, len(p.Funcs)),
		Stmts: optimizeStmts(p.Stmts),
	}
	for i, fn := range p.Funcs {
		out.Funcs[i] = &FuncDecl{
			Name:   fn.Name,
			Params: fn.Params,
			Body:   optimizeStmts(fn.Body),
			Line:   fn.Line,
			Col:    fn.Col,
		}
	}
	return out
}

func optimizeStmts(stmts []Stmt) []Stmt {
	var out []Stmt
	for _, s := range stmts {
		switch s := s.(type) {
		case *AssignStmt:
			out = append(out, &AssignStmt{Name: s.Name, Value: optimizeExpr(s.Value)})
		case *IndexAssignStmt:
			out = append(out, &IndexAssignStmt{
				Target: optimizeExpr(s.Target),
				Index:  optimizeExpr(s.Index),
				Op:     s.Op,
				Value:  optimizeExpr(s.Value),
			})
		case *ExprStmt:
			out = append(out, &ExprStmt{X: optimizeExpr(s.X)})
		case *IfStmt:
			cond := optimizeExpr(s.Cond)
			if tv, ok := constTruthy(cond); ok {
				if tv {
					out = append(out, optimizeStmts(s.Then)...)
				} else {
					out = append(out, optimizeStmts(s.Else)...)
				}
				continue
			}
			out = append(out, &IfStmt{
				Cond: cond,
				Then: optimizeStmts(s.Then),
				Else: optimizeStmts(s.Else),
			})
		case *WhileStmt:
			cond := optimizeExpr(s.Cond)
			if tv, ok := constTruthy(cond); ok && !tv {
				continue
			}
			out = append(out, &WhileStmt{Cond: cond, Body: optimizeStmts(s.Body)})
		case *ForStmt:
			var initStmt, postStmt Stmt
			if s.Init != nil {
				if opt := optimizeStmts([]Stmt{s.Init}); len(opt) > 0 {
					initStmt = opt[0]
				}
			}
			var cond Expr
			if s.Cond != nil {
				cond = optimizeExpr(s.Cond)
				if tv, ok := constTruthy(cond); ok && !tv {
					if initStmt != nil {
						out = append(out, initStmt)
					}
					continue
				}
			}
			if s.Post != nil {
				if opt := optimizeStmts([]Stmt{s.Post}); len(opt) > 0 {
					postStmt = opt[0]
				}
			}
			out = append(out, &ForStmt{
				Init: initStmt,
				Cond: cond,
				Post: postStmt,
				Body: optimizeStmts(s.Body),
			})
		case *ReturnStmt:
			var val Expr
			if s.Value != nil {
				val = optimizeExpr(s.Value)
			}
			out = append(out, &ReturnStmt{Value: val, Line: s.Line, Col: s.Col})
		default:
			out = append(out, s)
		}
	}
	return out
}

func constTruthy(e Expr) (bool, bool) {
	switch v := e.(type) {
	case *NumLit:
		return v.Value != 0, true
	case *FloatLit:
		return v.Value != 0.0, true
	case *StrLit:
		return len(v.Value) != 0, true
	}
	return false, false
}

func optimizeExpr(e Expr) Expr {
	switch e := e.(type) {
	case *UnaryOp:
		x := optimizeExpr(e.X)
		switch e.Op {
		case TOK_MINUS:
			switch v := x.(type) {
			case *NumLit:
				return &NumLit{Value: -v.Value}
			case *FloatLit:
				return &FloatLit{Value: -v.Value}
			}
		case TOK_BITNOT:
			if v, ok := x.(*NumLit); ok {
				return &NumLit{Value: ^v.Value}
			}
		case TOK_NOT:
			if tv, ok := constTruthy(x); ok {
				if tv {
					return &NumLit{Value: 0}
				}
				return &NumLit{Value: 1}
			}
		}
		return &UnaryOp{Op: e.Op, X: x}
	case *BinOp:
		l := optimizeExpr(e.L)
		r := optimizeExpr(e.R)
		if e.Op == TOK_AND {
			if lv, ok := constTruthy(l); ok {
				if !lv {
					return &NumLit{Value: 0}
				}
				if rv, ok := constTruthy(r); ok {
					if rv {
						return &NumLit{Value: 1}
					}
					return &NumLit{Value: 0}
				}
			}
			return &BinOp{Op: e.Op, L: l, R: r}
		}
		if e.Op == TOK_OR {
			if lv, ok := constTruthy(l); ok {
				if lv {
					return &NumLit{Value: 1}
				}
				if rv, ok := constTruthy(r); ok {
					if rv {
						return &NumLit{Value: 1}
					}
					return &NumLit{Value: 0}
				}
			}
			return &BinOp{Op: e.Op, L: l, R: r}
		}
		if folded, ok := foldConstBinOp(e.Op, l, r); ok {
			return folded
		}
		return &BinOp{Op: e.Op, L: l, R: r}
	case *CallExpr:
		args := make([]Expr, len(e.Args))
		for i, a := range e.Args {
			args[i] = optimizeExpr(a)
		}
		return &CallExpr{Name: e.Name, Args: args, Line: e.Line, Col: e.Col}
	case *ArgRef:
		return &ArgRef{Index: optimizeExpr(e.Index)}
	case *ArrayLit:
		elems := make([]Expr, len(e.Elems))
		for i, el := range e.Elems {
			elems[i] = optimizeExpr(el)
		}
		return &ArrayLit{Elems: elems}
	case *IndexExpr:
		return &IndexExpr{Target: optimizeExpr(e.Target), Index: optimizeExpr(e.Index)}
	default:
		return e
	}
}

func foldConstBinOp(op TokenType, l, r Expr) (Expr, bool) {
	// INT op INT
	if li, okL := l.(*NumLit); okL {
		if ri, okR := r.(*NumLit); okR {
			a, b := li.Value, ri.Value
			switch op {
			case TOK_PLUS:
				return &NumLit{Value: a + b}, true
			case TOK_MINUS:
				return &NumLit{Value: a - b}, true
			case TOK_MUL:
				return &NumLit{Value: a * b}, true
			case TOK_DIV:
				if b == 0 {
					return nil, false
				}
				return &NumLit{Value: a / b}, true
			case TOK_MOD:
				if b == 0 {
					return nil, false
				}
				return &NumLit{Value: a % b}, true
			case TOK_SHL:
				if b < 0 {
					return nil, false
				}
				return &NumLit{Value: a << uint(b)}, true
			case TOK_SHR:
				if b < 0 {
					return nil, false
				}
				return &NumLit{Value: a >> uint(b)}, true
			case TOK_BITAND:
				return &NumLit{Value: a & b}, true
			case TOK_BITOR:
				return &NumLit{Value: a | b}, true
			case TOK_BITXOR:
				return &NumLit{Value: a ^ b}, true
			case TOK_EQ:
				return boolLit(a == b), true
			case TOK_NE:
				return boolLit(a != b), true
			case TOK_LT:
				return boolLit(a < b), true
			case TOK_LE:
				return boolLit(a <= b), true
			case TOK_GT:
				return boolLit(a > b), true
			case TOK_GE:
				return boolLit(a >= b), true
			}
			return nil, false
		}
	}
	// STR op STR
	if ls, okL := l.(*StrLit); okL {
		if rs, okR := r.(*StrLit); okR {
			switch op {
			case TOK_PLUS:
				return &StrLit{Value: ls.Value + rs.Value}, true
			case TOK_EQ:
				return boolLit(ls.Value == rs.Value), true
			case TOK_NE:
				return boolLit(ls.Value != rs.Value), true
			case TOK_LT:
				return boolLit(ls.Value < rs.Value), true
			case TOK_LE:
				return boolLit(ls.Value <= rs.Value), true
			case TOK_GT:
				return boolLit(ls.Value > rs.Value), true
			case TOK_GE:
				return boolLit(ls.Value >= rs.Value), true
			}
			return nil, false
		}
	}
	// FLOAT/INT mixed arithmetic and comparisons
	lf, okL := constAsFloat(l)
	rf, okR := constAsFloat(r)
	if okL && okR {
		_, lIsF := l.(*FloatLit)
		_, rIsF := r.(*FloatLit)
		if lIsF || rIsF {
			switch op {
			case TOK_PLUS:
				return &FloatLit{Value: lf + rf}, true
			case TOK_MINUS:
				return &FloatLit{Value: lf - rf}, true
			case TOK_MUL:
				return &FloatLit{Value: lf * rf}, true
			case TOK_DIV:
				if rf == 0 {
					return nil, false
				}
				return &FloatLit{Value: lf / rf}, true
			case TOK_EQ:
				return boolLit(lf == rf), true
			case TOK_NE:
				return boolLit(lf != rf), true
			case TOK_LT:
				return boolLit(lf < rf), true
			case TOK_LE:
				return boolLit(lf <= rf), true
			case TOK_GT:
				return boolLit(lf > rf), true
			case TOK_GE:
				return boolLit(lf >= rf), true
			}
		}
	}
	return nil, false
}

func constAsFloat(e Expr) (float64, bool) {
	switch v := e.(type) {
	case *NumLit:
		return float64(v.Value), true
	case *FloatLit:
		return v.Value, true
	}
	return 0, false
}

func boolLit(b bool) *NumLit {
	if b {
		return &NumLit{Value: 1}
	}
	return &NumLit{Value: 0}
}

// inferScopeTypes conservatively infers static types for variables in a scope.
// Parameters (in exclude) are left Unknown. Any variable that could ever hold
// two different tags (including default uninitialized INT 0 if only assigned
// inside a conditional branch) resolves to typeStaticUnknown.
func inferScopeTypes(stmts []Stmt, exclude map[string]bool) map[string]int {
	// Track variables assigned unconditionally at top level before any read.
	topAssigned := map[string]bool{}
	readBeforeAssign := map[string]bool{}
	var markReads func(e Expr)
	markReads = func(e Expr) {
		if e == nil {
			return
		}
		switch e := e.(type) {
		case *VarRef:
			if !topAssigned[e.Name] {
				readBeforeAssign[e.Name] = true
			}
		case *UnaryOp:
			markReads(e.X)
		case *BinOp:
			markReads(e.L)
			markReads(e.R)
		case *CallExpr:
			for _, a := range e.Args {
				markReads(a)
			}
		case *ArgRef:
			markReads(e.Index)
		case *ArrayLit:
			for _, el := range e.Elems {
				markReads(el)
			}
		case *IndexExpr:
			markReads(e.Target)
			markReads(e.Index)
		}
	}
	var markStmtReads func(list []Stmt)
	markStmtReads = func(list []Stmt) {
		for _, s := range list {
			switch s := s.(type) {
			case *AssignStmt:
				markReads(s.Value)
			case *IndexAssignStmt:
				markReads(s.Target)
				markReads(s.Index)
				markReads(s.Value)
			case *ExprStmt:
				markReads(s.X)
			case *IfStmt:
				markReads(s.Cond)
				markStmtReads(s.Then)
				markStmtReads(s.Else)
			case *WhileStmt:
				markReads(s.Cond)
				markStmtReads(s.Body)
			case *ForStmt:
				if s.Init != nil {
					markStmtReads([]Stmt{s.Init})
				}
				markReads(s.Cond)
				markStmtReads(s.Body)
				if s.Post != nil {
					markStmtReads([]Stmt{s.Post})
				}
			case *ReturnStmt:
				markReads(s.Value)
			}
		}
	}
	for _, s := range stmts {
		if a, ok := s.(*AssignStmt); ok {
			markReads(a.Value)
			if !readBeforeAssign[a.Name] {
				topAssigned[a.Name] = true
			}
			continue
		}
		markStmtReads([]Stmt{s})
	}

	// Collect all assigned variables in this scope.
	assigned := map[string]bool{}
	var markAssigned func(list []Stmt)
	markAssigned = func(list []Stmt) {
		for _, s := range list {
			switch s := s.(type) {
			case *AssignStmt:
				assigned[s.Name] = true
			case *IfStmt:
				markAssigned(s.Then)
				markAssigned(s.Else)
			case *WhileStmt:
				markAssigned(s.Body)
			case *ForStmt:
				if s.Init != nil {
					markAssigned([]Stmt{s.Init})
				}
				markAssigned(s.Body)
				if s.Post != nil {
					markAssigned([]Stmt{s.Post})
				}
			}
		}
	}
	markAssigned(stmts)

	// Lattice fixed-point: Unset < {TagInt, TagFloat, TagStr, TagArray} < Unknown.
	types := map[string]int{}
	for name := range assigned {
		if exclude[name] {
			types[name] = typeStaticUnknown
		} else {
			types[name] = typeStaticUnset
		}
	}

	joinType := func(a, b int) int {
		if a == typeStaticUnset {
			return b
		}
		if b == typeStaticUnset {
			return a
		}
		if a == b {
			return a
		}
		return typeStaticUnknown
	}

	for pass := 0; pass < 8; pass++ {
		changed := false
		next := make(map[string]int, len(types))
		for k, v := range types {
			next[k] = v
		}
		merge := func(name string, t int) {
			if exclude[name] {
				return
			}
			cur := next[name]
			if t == typeStaticUnset {
				return
			}
			if !topAssigned[name] && t != TagInt {
				t = typeStaticUnknown
			}
			merged := joinType(cur, t)
			if merged != cur {
				next[name] = merged
				changed = true
			}
		}
		var walk func(list []Stmt)
		walk = func(list []Stmt) {
			for _, s := range list {
				switch s := s.(type) {
				case *AssignStmt:
					merge(s.Name, inferExprType(s.Value, next))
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
		walk(stmts)
		types = next
		if !changed {
			break
		}
	}
	// Resolve any remaining Unset entries to Unknown.
	for k, v := range types {
		if v == typeStaticUnset {
			types[k] = typeStaticUnknown
		}
	}
	return types
}

func inferExprType(e Expr, env map[string]int) int {
	switch e := e.(type) {
	case *NumLit, *NargExpr:
		return TagInt
	case *FloatLit:
		return TagFloat
	case *StrLit, *ArgRef:
		return TagStr
	case *ArrayLit:
		return TagArray
	case *VarRef:
		if t, ok := env[e.Name]; ok {
			return t
		}
		return typeStaticUnknown
	case *UnaryOp:
		switch e.Op {
		case TOK_NOT, TOK_BITNOT:
			return TagInt
		case TOK_MINUS:
			t := inferExprType(e.X, env)
			if t == TagInt || t == TagFloat || t == typeStaticUnset {
				return t
			}
		}
		return typeStaticUnknown
	case *BinOp:
		switch e.Op {
		case TOK_AND, TOK_OR, TOK_EQ, TOK_NE, TOK_LT, TOK_LE, TOK_GT, TOK_GE,
			TOK_MOD, TOK_SHL, TOK_SHR, TOK_BITAND, TOK_BITOR, TOK_BITXOR:
			return TagInt
		}
		lt := inferExprType(e.L, env)
		rt := inferExprType(e.R, env)
		if lt == typeStaticUnset || rt == typeStaticUnset {
			if lt == typeStaticUnknown || rt == typeStaticUnknown {
				return typeStaticUnknown
			}
			return typeStaticUnset
		}
		if lt == TagInt && rt == TagInt {
			return TagInt
		}
		if (lt == TagFloat && (rt == TagFloat || rt == TagInt)) ||
			(rt == TagFloat && (lt == TagFloat || lt == TagInt)) {
			return TagFloat
		}
		if e.Op == TOK_PLUS && lt == TagStr && rt == TagStr {
			return TagStr
		}
		return typeStaticUnknown
	case *CallExpr:
		switch e.Name {
		case "int", "len", "rand", "floor", "ceil", "index", "byte", "write_file", "push":
			return TagInt
		case "float", "sqrt":
			return TagFloat
		case "str", "substr", "chr", "readline", "read_file":
			return TagStr
		case "array":
			return TagArray
		case "abs":
			if len(e.Args) == 1 {
				t := inferExprType(e.Args[0], env)
				if t == TagInt || t == TagFloat || t == typeStaticUnset {
					return t
				}
			}
		case "min", "max":
			if len(e.Args) == 2 {
				lt := inferExprType(e.Args[0], env)
				rt := inferExprType(e.Args[1], env)
				if lt == typeStaticUnset || rt == typeStaticUnset {
					if lt == typeStaticUnknown || rt == typeStaticUnknown {
						return typeStaticUnknown
					}
					return typeStaticUnset
				}
				if lt == TagInt && rt == TagInt {
					return TagInt
				}
				if (lt == TagFloat || lt == TagInt) && (rt == TagFloat || rt == TagInt) {
					return TagFloat
				}
			}
		}
		return typeStaticUnknown
	}
	return typeStaticUnknown
}
