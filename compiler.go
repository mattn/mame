package mame

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
)

type Compiler struct {
	input          string
	pos            int
	tokens         []Token
	tokenPos       int
	program            *Program
	vars               map[string]bool
	varValues          map[string]Value
	funcs              map[string]*FuncDecl
	funcLocals         map[string][]string
	callStack          []map[string]Value
	curFunc            string
	localOffsets       map[string]int
	globalTypes        map[string]int
	varTypes           map[string]int
	targetOS           string
	args               []string
	usesArg        bool
	usesPrint      bool
	usesPrintStr   bool
	usesPrintFloat bool
	usesStrToInt   bool
	usesIntToStr   bool
	usesStrToFloat bool
	usesFloatToStr bool
	usesRand       bool
	usesPanic      bool
	usesOpTypeErr      bool
	usesNegShift       bool
	usesSqrtNeg        bool
	usesIdxOob         bool
	usesStrConcat      bool
	usesStrCmp         bool
	usesStrSubstr      bool
	usesStrIndex       bool
	usesChr            bool
	usesReadline       bool
	usesReadFile       bool
	usesWriteFile      bool
	usesIOErr          bool
	usesArray          bool
	strLits            []string
	labelCnt           int
	loopEndLabels      []string
	loopContinueLabels []string
	in                 io.Reader
	inReader           *bufio.Reader
	out                io.Writer
}

func (c *Compiler) evalOut() io.Writer {
	if c.out != nil {
		return c.out
	}
	return os.Stdout
}

type breakSignal struct{ line, col int }
type continueSignal struct{ line, col int }
type returnSignal struct {
	val  Value
	line int
	col  int
}

func (c *Compiler) SetTargetOS(goos string) {
	c.targetOS = goos
}

func (c *Compiler) goos() string {
	if c.targetOS != "" {
		return c.targetOS
	}
	return runtime.GOOS
}

func (c *Compiler) usesHeap() bool {
	return c.usesArg || c.usesIntToStr || c.usesFloatToStr || c.usesStrConcat || c.usesStrSubstr || c.usesChr || c.usesReadline || c.usesReadFile || c.usesArray
}

func (c *Compiler) usesFloatRender() bool {
	return c.usesPrintFloat || c.usesFloatToStr
}

func NewCompiler(input string) *Compiler {
	return &Compiler{
		input:  input,
		tokens: make([]Token, 0),
	}
}

func (c *Compiler) Eval(args ...string) int {
	val, err := c.EvalErr(args...)
	if err != nil {
		panic(err.Error())
	}
	return val
}

func (c *Compiler) EvalErr(args ...string) (ret int, err error) {
	if c.program == nil {
		if _, err := c.ParseErr(); err != nil {
			return 0, err
		}
	}
	c.varValues = map[string]Value{}
	c.funcs = map[string]*FuncDecl{}
	c.funcLocals = map[string][]string{}
	for _, fn := range c.program.Funcs {
		c.funcs[fn.Name] = fn
		c.funcLocals[fn.Name] = collectFuncLocals(fn)
	}
	c.callStack = nil
	c.args = args
	c.inReader = nil
	var result Value
	defer func() {
		if r := recover(); r != nil {
			switch v := r.(type) {
			case breakSignal:
				err = &CompileError{Line: v.line, Col: v.col, Message: "break outside of loop"}
			case continueSignal:
				err = &CompileError{Line: v.line, Col: v.col, Message: "continue outside of loop"}
			case returnSignal:
				err = &CompileError{Line: v.line, Col: v.col, Message: "return outside of function"}
			case *CompileError:
				err = v
			case string:
				err = &CompileError{Message: v}
			case error:
				err = v
			default:
				panic(r)
			}
		}
	}()
	for _, stmt := range c.program.Stmts {
		result = c.evalStmt(stmt)
	}
	return result.I, nil
}

func (c *Compiler) evalStmt(s Stmt) Value {
	switch s := s.(type) {
	case *AssignStmt:
		v := c.evalExpr(s.Value)
		if len(c.callStack) > 0 {
			c.callStack[len(c.callStack)-1][s.Name] = v
		} else {
			c.varValues[s.Name] = v
		}
		return v
	case *IndexAssignStmt:
		target := c.evalExpr(s.Target)
		idx := c.evalExpr(s.Index)
		if target.Tag != TagArray || idx.Tag != TagInt {
			panic("invalid operand types")
		}
		elems := *target.Arr
		if idx.I < 0 || idx.I >= len(elems) {
			panic("index out of range")
		}
		v := c.evalExpr(s.Value)
		if s.Op != 0 {
			v = evalBinOpValues(s.Op, elems[idx.I], v)
		}
		elems[idx.I] = v
		return v
	case *ExprStmt:
		return c.evalExpr(s.X)
	case *IfStmt:
		var result Value
		var branch []Stmt
		if isTruthy(c.evalExpr(s.Cond)) {
			branch = s.Then
		} else {
			branch = s.Else
		}
		for _, t := range branch {
			result = c.evalStmt(t)
		}
		return result
	case *WhileStmt:
		var result Value
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(breakSignal); !ok {
						panic(r)
					}
				}
			}()
			for isTruthy(c.evalExpr(s.Cond)) {
				func() {
					defer func() {
						if r := recover(); r != nil {
							if _, ok := r.(continueSignal); !ok {
								panic(r)
							}
						}
					}()
					for _, t := range s.Body {
						result = c.evalStmt(t)
					}
				}()
			}
		}()
		return result
	case *ForStmt:
		var result Value
		if s.Init != nil {
			c.evalStmt(s.Init)
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					if _, ok := r.(breakSignal); !ok {
						panic(r)
					}
				}
			}()
			for s.Cond == nil || isTruthy(c.evalExpr(s.Cond)) {
				func() {
					defer func() {
						if r := recover(); r != nil {
							if _, ok := r.(continueSignal); !ok {
								panic(r)
							}
						}
					}()
					for _, t := range s.Body {
						result = c.evalStmt(t)
					}
				}()
				if s.Post != nil {
					c.evalStmt(s.Post)
				}
			}
		}()
		return result
	case *BreakStmt:
		panic(breakSignal{line: s.Line, col: s.Col})
	case *ContinueStmt:
		panic(continueSignal{line: s.Line, col: s.Col})
	case *ReturnStmt:
		var v Value
		if s.Value != nil {
			v = c.evalExpr(s.Value)
		}
		panic(returnSignal{val: v, line: s.Line, col: s.Col})
	}
	panic("unknown stmt")
}

func (c *Compiler) evalExpr(e Expr) Value {
	switch e := e.(type) {
	case *NumLit:
		return intVal(e.Value)
	case *FloatLit:
		return floatVal(e.Value)
	case *ArgRef:
		idxVal := c.evalExpr(e.Index)
		if idxVal.Tag != TagInt {
			panic("invalid operand types")
		}
		idx := idxVal.I
		if idx < 1 || idx > len(c.args) {
			panic(fmt.Sprintf("arg(%d) not provided", idx))
		}
		return strVal(c.args[idx-1])
	case *NargExpr:
		return intVal(len(c.args))
	case *VarRef:
		if len(c.callStack) > 0 {
			frame := c.callStack[len(c.callStack)-1]
			if v, ok := frame[e.Name]; ok {
				return v
			}
		}
		return c.varValues[e.Name]
	case *ArrayLit:
		elems := make([]Value, len(e.Elems))
		for i, el := range e.Elems {
			elems[i] = c.evalExpr(el)
		}
		return arrayVal(elems)
	case *IndexExpr:
		target := c.evalExpr(e.Target)
		idx := c.evalExpr(e.Index)
		if target.Tag != TagArray || idx.Tag != TagInt {
			panic("invalid operand types")
		}
		elems := *target.Arr
		if idx.I < 0 || idx.I >= len(elems) {
			panic("index out of range")
		}
		return elems[idx.I]
	case *CallExpr:
		switch e.Name {
		case "print":
			var last Value
			for _, arg := range e.Args {
				v := c.evalExpr(arg)
				fmt.Fprint(c.evalOut(), formatValueMame(v))
				last = v
			}
			return last
		case "println":
			var last Value
			for i, arg := range e.Args {
				if i > 0 {
					fmt.Fprint(c.evalOut(), " ")
				}
				v := c.evalExpr(arg)
				fmt.Fprint(c.evalOut(), formatValueMame(v))
				last = v
			}
			fmt.Fprintln(c.evalOut())
			return last
		case "int":
			if len(e.Args) != 1 {
				panic(fmt.Sprintf("int takes 1 arg, got %d", len(e.Args)))
			}
			v := c.evalExpr(e.Args[0])
			switch v.Tag {
			case TagInt:
				return v
			case TagFloat:
				return intVal(int(v.F))
			case TagStr:
				n, err := strconv.Atoi(v.S)
				if err != nil {
					panic(fmt.Sprintf("int(%q): %v", v.S, err))
				}
				return intVal(n)
			}
			panic("int(): unknown tag")
		case "float":
			if len(e.Args) != 1 {
				panic(fmt.Sprintf("float takes 1 arg, got %d", len(e.Args)))
			}
			v := c.evalExpr(e.Args[0])
			switch v.Tag {
			case TagFloat:
				return v
			case TagInt:
				return floatVal(float64(v.I))
			case TagStr:
				f, ok := atofMame(v.S)
				if !ok {
					panic(fmt.Sprintf("float(%q): invalid syntax", v.S))
				}
				return floatVal(f)
			}
			panic("float(): unknown tag")
		case "str":
			if len(e.Args) != 1 {
				panic(fmt.Sprintf("str takes 1 arg, got %d", len(e.Args)))
			}
			v := c.evalExpr(e.Args[0])
			switch v.Tag {
			case TagStr:
				return v
			case TagInt:
				return strVal(strconv.Itoa(v.I))
			case TagFloat:
				return strVal(formatFloatMame(v.F))
			}
			panic("str(): unknown tag")
		case "len":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "len takes 1 arg, got %d", len(e.Args))
			}
			v := c.evalExpr(e.Args[0])
			switch v.Tag {
			case TagStr:
				return intVal(len(v.S))
			case TagArray:
				return intVal(len(*v.Arr))
			default:
				panic("len() expects a string or array")
			}
		case "panic":
			if len(e.Args) != 1 {
				panic(fmt.Sprintf("panic takes 1 arg, got %d", len(e.Args)))
			}
			v := c.evalExpr(e.Args[0])
			if v.Tag != TagStr {
				panic("panic() expects a string")
			}
			panic(v.S)
		case "rand":
			if len(e.Args) != 0 {
				c.errorAt(e.Line, e.Col, "rand takes 0 args, got %d", len(e.Args))
			}
			var b [8]byte
			if _, err := rand.Read(b[:]); err != nil {
				panic(fmt.Sprintf("rand(): %v", err))
			}
			return intVal(int(binary.LittleEndian.Uint64(b[:]) >> 1))
		case "abs":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "abs takes 1 arg, got %d", len(e.Args))
			}
			v := c.evalExpr(e.Args[0])
			switch v.Tag {
			case TagInt:
				if v.I < 0 {
					return intVal(-v.I)
				}
				return v
			case TagFloat:
				return floatVal(math.Abs(v.F))
			default:
				panic("invalid operand types")
			}
		case "min", "max":
			if len(e.Args) != 2 {
				c.errorAt(e.Line, e.Col, "%s takes 2 args, got %d", e.Name, len(e.Args))
			}
			a := c.evalExpr(e.Args[0])
			b := c.evalExpr(e.Args[1])
			if a.Tag == TagStr || b.Tag == TagStr {
				panic("invalid operand types")
			}
			if a.Tag == TagFloat || b.Tag == TagFloat {
				af := a.F
				if a.Tag == TagInt {
					af = float64(a.I)
				}
				bf := b.F
				if b.Tag == TagInt {
					bf = float64(b.I)
				}
				if e.Name == "min" {
					if af < bf {
						return floatVal(af)
					}
					return floatVal(bf)
				}
				if af > bf {
					return floatVal(af)
				}
				return floatVal(bf)
			}
			if e.Name == "min" {
				if a.I < b.I {
					return a
				}
				return b
			}
			if a.I > b.I {
				return a
			}
			return b
		case "sqrt":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "sqrt takes 1 arg, got %d", len(e.Args))
			}
			v := c.evalExpr(e.Args[0])
			var f float64
			switch v.Tag {
			case TagInt:
				f = float64(v.I)
			case TagFloat:
				f = v.F
			default:
				panic("invalid operand types")
			}
			if f < 0 {
				panic("sqrt of negative number")
			}
			return floatVal(math.Sqrt(f))
		case "floor", "ceil":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "%s takes 1 arg, got %d", e.Name, len(e.Args))
			}
			v := c.evalExpr(e.Args[0])
			switch v.Tag {
			case TagInt:
				return v
			case TagFloat:
				if e.Name == "floor" {
					return intVal(int(math.Floor(v.F)))
				}
				return intVal(int(math.Ceil(v.F)))
			default:
				panic("invalid operand types")
			}
		case "substr":
			if len(e.Args) != 2 && len(e.Args) != 3 {
				c.errorAt(e.Line, e.Col, "substr takes 2 or 3 args, got %d", len(e.Args))
			}
			sv := c.evalExpr(e.Args[0])
			startv := c.evalExpr(e.Args[1])
			if sv.Tag != TagStr || startv.Tag != TagInt {
				panic("invalid operand types")
			}
			start := startv.I
			length := len(sv.S)
			if len(e.Args) == 3 {
				lenv := c.evalExpr(e.Args[2])
				if lenv.Tag != TagInt {
					panic("invalid operand types")
				}
				length = lenv.I
			}
			if start < 0 {
				start = 0
			}
			if start > len(sv.S) {
				start = len(sv.S)
			}
			if length < 0 {
				length = 0
			}
			if start+length > len(sv.S) {
				length = len(sv.S) - start
			}
			return strVal(sv.S[start : start+length])
		case "index":
			if len(e.Args) != 2 {
				c.errorAt(e.Line, e.Col, "index takes 2 args, got %d", len(e.Args))
			}
			sv := c.evalExpr(e.Args[0])
			subv := c.evalExpr(e.Args[1])
			if sv.Tag != TagStr || subv.Tag != TagStr {
				panic("invalid operand types")
			}
			return intVal(strings.Index(sv.S, subv.S))
		case "byte":
			if len(e.Args) != 2 {
				c.errorAt(e.Line, e.Col, "byte takes 2 args, got %d", len(e.Args))
			}
			sv := c.evalExpr(e.Args[0])
			iv := c.evalExpr(e.Args[1])
			if sv.Tag != TagStr || iv.Tag != TagInt {
				panic("invalid operand types")
			}
			if iv.I < 0 || iv.I >= len(sv.S) {
				panic("index out of range")
			}
			return intVal(int(sv.S[iv.I]))
		case "chr":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "chr takes 1 arg, got %d", len(e.Args))
			}
			nv := c.evalExpr(e.Args[0])
			if nv.Tag != TagInt {
				panic("invalid operand types")
			}
			r := rune(nv.I)
			if nv.I < 0 || nv.I > 0x10FFFF {
				r = '\uFFFD'
			}
			return strVal(string(r))
		case "readline":
			if len(e.Args) != 0 {
				c.errorAt(e.Line, e.Col, "readline takes 0 args, got %d", len(e.Args))
			}
			if c.inReader == nil {
				r := c.in
				if r == nil {
					r = os.Stdin
				}
				c.inReader = bufio.NewReader(r)
			}
			line, err := c.inReader.ReadString('\n')
			if err != nil && len(line) == 0 {
				return strVal("")
			}
			line = strings.TrimSuffix(line, "\n")
			line = strings.TrimSuffix(line, "\r")
			return strVal(line)
		case "read_file":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "read_file takes 1 arg, got %d", len(e.Args))
			}
			pv := c.evalExpr(e.Args[0])
			if pv.Tag != TagStr {
				panic("invalid operand types")
			}
			b, err := os.ReadFile(pv.S)
			if err != nil {
				panic("io error")
			}
			return strVal(string(b))
		case "write_file":
			if len(e.Args) != 2 {
				c.errorAt(e.Line, e.Col, "write_file takes 2 args, got %d", len(e.Args))
			}
			pv := c.evalExpr(e.Args[0])
			cv := c.evalExpr(e.Args[1])
			if pv.Tag != TagStr || cv.Tag != TagStr {
				panic("invalid operand types")
			}
			if err := os.WriteFile(pv.S, []byte(cv.S), 0644); err != nil {
				panic("io error")
			}
			return intVal(len(cv.S))
		case "array":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "array takes 1 arg, got %d", len(e.Args))
			}
			nv := c.evalExpr(e.Args[0])
			if nv.Tag != TagInt {
				panic("invalid operand types")
			}
			if nv.I < 0 {
				panic("index out of range")
			}
			elems := make([]Value, nv.I)
			return arrayVal(elems)
		case "push":
			if len(e.Args) != 2 {
				c.errorAt(e.Line, e.Col, "push takes 2 args, got %d", len(e.Args))
			}
			av := c.evalExpr(e.Args[0])
			val := c.evalExpr(e.Args[1])
			if av.Tag != TagArray {
				panic("invalid operand types")
			}
			*av.Arr = append(*av.Arr, val)
			return intVal(len(*av.Arr))
		case "pop":
			if len(e.Args) != 1 {
				c.errorAt(e.Line, e.Col, "pop takes 1 arg, got %d", len(e.Args))
			}
			av := c.evalExpr(e.Args[0])
			if av.Tag != TagArray {
				panic("invalid operand types")
			}
			elems := *av.Arr
			if len(elems) == 0 {
				panic("index out of range")
			}
			last := elems[len(elems)-1]
			*av.Arr = elems[:len(elems)-1]
			return last
		}
		if fn, ok := c.funcs[e.Name]; ok {
			if len(e.Args) != len(fn.Params) {
				c.errorAt(e.Line, e.Col, "%s takes %d args, got %d", e.Name, len(fn.Params), len(e.Args))
			}
			argVals := make([]Value, len(e.Args))
			for i, a := range e.Args {
				argVals[i] = c.evalExpr(a)
			}
			frame := make(map[string]Value, len(c.funcLocals[fn.Name]))
			for _, name := range c.funcLocals[fn.Name] {
				frame[name] = intVal(0)
			}
			for i, p := range fn.Params {
				frame[p] = argVals[i]
			}
			c.callStack = append(c.callStack, frame)
			var retVal Value
			func() {
				defer func() {
					c.callStack = c.callStack[:len(c.callStack)-1]
					if r := recover(); r != nil {
						if rs, ok := r.(returnSignal); ok {
							retVal = rs.val
							return
						}
						panic(r)
					}
				}()
				for _, st := range fn.Body {
					c.evalStmt(st)
				}
			}()
			return retVal
		}
		c.errorAt(e.Line, e.Col, "unknown function: %s", e.Name)
	case *StrLit:
		return strVal(e.Value)
	case *UnaryOp:
		v := c.evalExpr(e.X)
		switch e.Op {
		case TOK_NOT:
			return boolVal(!isTruthy(v))
		case TOK_BITNOT:
			if v.Tag != TagInt {
				panic("invalid operand types")
			}
			return intVal(^v.I)
		case TOK_MINUS:
			switch v.Tag {
			case TagInt:
				return intVal(-v.I)
			case TagFloat:
				return floatVal(-v.F)
			default:
				panic("invalid operand types")
			}
		default:
			panic("unknown unary op")
		}
	case *BinOp:
		if e.Op == TOK_AND {
			if !isTruthy(c.evalExpr(e.L)) {
				return intVal(0)
			}
			return boolVal(isTruthy(c.evalExpr(e.R)))
		}
		if e.Op == TOK_OR {
			if isTruthy(c.evalExpr(e.L)) {
				return intVal(1)
			}
			return boolVal(isTruthy(c.evalExpr(e.R)))
		}
		l := c.evalExpr(e.L)
		r := c.evalExpr(e.R)
		return evalBinOpValues(e.Op, l, r)
	}
	panic("unknown expr")
}

func evalBinOpValues(op TokenType, l, r Value) Value {
	if l.Tag == TagArray || r.Tag == TagArray {
		panic("invalid operand types")
	}
	if l.Tag == TagStr || r.Tag == TagStr {
		if l.Tag == TagStr && r.Tag == TagStr {
			switch op {
			case TOK_PLUS:
				return strVal(l.S + r.S)
			case TOK_EQ:
				return boolVal(l.S == r.S)
			case TOK_NE:
				return boolVal(l.S != r.S)
			case TOK_LT:
				return boolVal(l.S < r.S)
			case TOK_LE:
				return boolVal(l.S <= r.S)
			case TOK_GT:
				return boolVal(l.S > r.S)
			case TOK_GE:
				return boolVal(l.S >= r.S)
			}
		}
		panic("invalid operand types")
	}
	if op == TOK_MOD {
		if l.Tag != TagInt || r.Tag != TagInt {
			panic("invalid operand types")
		}
		if r.I == 0 {
			panic("division by zero")
		}
		return intVal(l.I % r.I)
	}
	if op == TOK_BITAND || op == TOK_BITOR || op == TOK_BITXOR {
		if l.Tag != TagInt || r.Tag != TagInt {
			panic("invalid operand types")
		}
		switch op {
		case TOK_BITAND:
			return intVal(l.I & r.I)
		case TOK_BITOR:
			return intVal(l.I | r.I)
		case TOK_BITXOR:
			return intVal(l.I ^ r.I)
		}
	}
	if op == TOK_SHL || op == TOK_SHR {
		if l.Tag != TagInt || r.Tag != TagInt {
			panic("invalid operand types")
		}
		if r.I < 0 {
			panic("negative shift amount")
		}
		if op == TOK_SHL {
			return intVal(l.I << uint(r.I))
		}
		return intVal(l.I >> uint(r.I))
	}
	if l.Tag == TagFloat || r.Tag == TagFloat {
		lf := l.F
		if l.Tag == TagInt {
			lf = float64(l.I)
		}
		rf := r.F
		if r.Tag == TagInt {
			rf = float64(r.I)
		}
		switch op {
		case TOK_PLUS:
			return floatVal(lf + rf)
		case TOK_MINUS:
			return floatVal(lf - rf)
		case TOK_MUL:
			return floatVal(lf * rf)
		case TOK_DIV:
			return floatVal(lf / rf)
		case TOK_EQ:
			return boolVal(lf == rf)
		case TOK_NE:
			return boolVal(lf != rf)
		case TOK_LT:
			return boolVal(lf < rf)
		case TOK_LE:
			return boolVal(lf <= rf)
		case TOK_GT:
			return boolVal(lf > rf)
		case TOK_GE:
			return boolVal(lf >= rf)
		}
	}
	li := l.I
	ri := r.I
	switch op {
	case TOK_PLUS:
		return intVal(li + ri)
	case TOK_MINUS:
		return intVal(li - ri)
	case TOK_MUL:
		return intVal(li * ri)
	case TOK_DIV:
		if ri == 0 {
			panic("division by zero")
		}
		return intVal(li / ri)
	case TOK_EQ:
		return boolVal(li == ri)
	case TOK_NE:
		return boolVal(li != ri)
	case TOK_LT:
		return boolVal(li < ri)
	case TOK_LE:
		return boolVal(li <= ri)
	case TOK_GT:
		return boolVal(li > ri)
	case TOK_GE:
		return boolVal(li >= ri)
	}
	panic("unknown binop")
}

func formatValueMame(v Value) string {
	switch v.Tag {
	case TagStr:
		return v.S
	case TagFloat:
		return formatFloatMame(v.F)
	case TagArray:
		var sb strings.Builder
		sb.WriteByte('[')
		for i, el := range *v.Arr {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(formatValueMame(el))
		}
		sb.WriteByte(']')
		return sb.String()
	default:
		return strconv.Itoa(v.I)
	}
}

func boolVal(b bool) Value {
	if b {
		return intVal(1)
	}
	return intVal(0)
}

func isTruthy(v Value) bool {
	switch v.Tag {
	case TagFloat:
		return v.F != 0.0
	case TagStr:
		return len(v.S) != 0
	case TagArray:
		return len(*v.Arr) != 0
	default:
		return v.I != 0
	}
}

// formatFloatMame renders a float using floatPrintDigits fractional digits,
// then trims trailing zeros while keeping at least one digit after '.'. The
// asm renderer in codegen.go uses the same rule.
func formatFloatMame(v float64) string {
	s := fmt.Sprintf("%.*f", floatPrintDigits, v)
	dot := strings.IndexByte(s, '.')
	if dot < 0 {
		return s
	}
	end := len(s)
	for end > dot+2 && s[end-1] == '0' {
		end--
	}
	return s[:end]
}

// atofMame mirrors __str_to_float so eval and compile reject the same inputs.
func atofMame(s string) (float64, bool) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	neg := false
	if i < len(s) {
		switch s[i] {
		case '-':
			neg = true
			i++
		case '+':
			i++
		}
	}
	var result float64
	digit := false
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		result = result*10 + float64(s[i]-'0')
		digit = true
		i++
	}
	if i < len(s) && s[i] == '.' {
		i++
		scale := 1.0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			scale /= 10
			result += float64(s[i]-'0') * scale
			digit = true
			i++
		}
	}
	if !digit || i != len(s) {
		return 0, false
	}
	if neg {
		result = -result
	}
	return result, true
}

func (c *Compiler) Compile(w io.Writer) (err error) {
	if c.program == nil {
		if _, err := c.ParseErr(); err != nil {
			return err
		}
	}
	defer func() {
		if r := recover(); r != nil {
			switch v := r.(type) {
			case *CompileError:
				err = v
			case string:
				err = &CompileError{Message: v}
			case error:
				err = v
			default:
				panic(r)
			}
		}
	}()
	c.vars = map[string]bool{}
	optProg := optimizeProgram(c.program)
	savedProg := c.program
	c.program = optProg
	defer func() { c.program = savedProg }()
	c.funcs = map[string]*FuncDecl{}
	for _, fn := range c.program.Funcs {
		c.funcs[fn.Name] = fn
	}
	c.globalTypes = inferScopeTypes(c.program.Stmts, nil)
	c.varTypes = c.globalTypes
	c.curFunc = ""
	c.localOffsets = nil
	c.strLits = nil
	c.labelCnt = 0
	c.loopEndLabels = nil
	c.loopContinueLabels = nil
	c.usesPanic = false
	c.usesOpTypeErr = false
	c.usesNegShift = false
	c.usesSqrtNeg = false
	c.usesIdxOob = false
	c.usesStrConcat = false
	c.usesStrCmp = false
	c.usesStrSubstr = false
	c.usesStrIndex = false
	c.usesChr = false
	c.usesReadline = false
	c.usesReadFile = false
	c.usesWriteFile = false
	c.usesIOErr = false
	c.usesArray = false
	c.usesRand = false
	c.usesPrint = false
	c.usesPrintFloat = false

	switch c.goos() {
	case "windows":
		return c.compileWindows(w)
	case "darwin":
		return c.compileDarwin(w)
	default:
		return c.compileLinux(w)
	}
}
