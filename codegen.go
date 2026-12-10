package mame

import (
	"fmt"
	"io"
	"math"
	"strings"
)

const (
	commentColumn = 32
	heapSize      = 1 << 20 // 1 MiB initial BSS heap chunk
	heapGrowSize  = 4 << 20 // 4 MiB OS-allocated expansion chunk
	ioBufSize     = 65536
	pathBufSize   = 4096
	// floatPrintDigits is the number of fractional digits computed when
	// rendering a float via print/println/str. Trailing zeros are then
	// trimmed so "3.0" stays "3.0" but "3.140000..." collapses. 17 is the
	// round-trip-safe width for IEEE 754 doubles.
	floatPrintDigits = 17
)

// floatPrintScale returns 10^floatPrintDigits.
func floatPrintScale() int64 {
	s := int64(1)
	for i := 0; i < floatPrintDigits; i++ {
		s *= 10
	}
	return s
}

// numericBufSize is the size of the global `buffer` used by integer and
// float renderers. Must hold a 20-digit int64 + sign + '.' + N fractional
// digits, with some slack. Rounded up to a multiple of 16.
func numericBufSize() int {
	minSize := 32
	needed := 22 + floatPrintDigits
	if needed > minSize {
		minSize = needed
	}
	return (minSize + 15) &^ 15
}

func write(w io.Writer, code string, comment ...string) {
	line := code
	if len(comment) > 0 && comment[0] != "" {
		pad := commentColumn - len(line)
		if pad < 1 {
			pad = 1
		}
		line += strings.Repeat(" ", pad) + "# " + comment[0]
	}
	w.Write([]byte(line + "\n"))
}

// Slot layout (16 bytes, every value uniform):
//   +0  tag       (0 = INT, 1 = STR, 2 = FLOAT)
//   +8  payload   (INT: the value; STR: ptr to heap object; FLOAT: double bits)
//
// Heap object (for both static literals and dynamic strings):
//   +0  refcount  (placeholder, always 0 for now; reserved for future RC/GC)
//   +8  len       (byte length)
//   +16 bytes...  (UTF-8)
//
// The 16-byte slot keeps the stack naturally 16-aligned, so internal calls
// don't need ad-hoc subq/addq dance.

func (c *Compiler) emitProgram(w io.Writer) {
	for _, stmt := range c.program.Stmts {
		c.emitStmt(w, stmt)
	}
}

func (c *Compiler) emitStmt(w io.Writer, s Stmt) {
	switch s := s.(type) {
	case *AssignStmt:
		c.emitExpr(w, s.Value)
		write(w, "  popq %rax", "Pop payload")
		write(w, "  popq %rbx", "Pop tag")
		if off, ok := c.localOffsets[s.Name]; ok {
			write(w, fmt.Sprintf("  movq %%rbx, %d(%%rbp)", off), "Store local tag "+s.Name)
			write(w, fmt.Sprintf("  movq %%rax, %d(%%rbp)", off+8), "Store local payload "+s.Name)
		} else {
			c.vars[s.Name] = true
			write(w, fmt.Sprintf("  movq %%rbx, var_%s(%%rip)", s.Name), "Store tag")
			write(w, fmt.Sprintf("  movq %%rax, var_%s+8(%%rip)", s.Name), "Store payload")
		}
	case *IndexAssignStmt:
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesIdxOob = true
		c.emitExpr(w, s.Target)
		c.emitExpr(w, s.Index)
		if s.Op != 0 {
			// Read old element onto stack without popping target/index.
			write(w, "  movq 0(%rsp), %rax", "idx payload")
			write(w, "  movq 8(%rsp), %r9", "idx tag")
			write(w, "  movq 16(%rsp), %rbx", "arr payload")
			write(w, "  movq 24(%rsp), %r10", "arr tag")
			write(w, "  cmpq $3, %r10", "target == ARRAY?")
			write(w, "  jne __op_type_err")
			write(w, "  testq %r9, %r9", "idx == INT?")
			write(w, "  jnz __op_type_err")
			write(w, "  testq %rax, %rax", "idx < 0?")
			write(w, "  js __idx_oob")
			write(w, "  cmpq 8(%rbx), %rax", "idx >= len?")
			write(w, "  jae __idx_oob")
			write(w, "  movq 24(%rbx), %rcx", "data ptr")
			write(w, "  shlq $4, %rax", "idx * 16")
			write(w, "  pushq (%rcx,%rax)", "old elem tag")
			write(w, "  pushq 8(%rcx,%rax)", "old elem payload")
			c.emitExpr(w, s.Value)
			c.emitBinOpFromStack(w, s.Op)
		} else {
			c.emitExpr(w, s.Value)
		}
		write(w, "  popq %rdx", "val payload")
		write(w, "  popq %r8", "val tag")
		write(w, "  popq %rax", "idx payload")
		write(w, "  popq %r9", "idx tag")
		write(w, "  popq %rbx", "arr payload")
		write(w, "  popq %r10", "arr tag")
		write(w, "  cmpq $3, %r10", "target == ARRAY?")
		write(w, "  jne __op_type_err")
		write(w, "  testq %r9, %r9", "idx == INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  testq %rax, %rax", "idx < 0?")
		write(w, "  js __idx_oob")
		write(w, "  cmpq 8(%rbx), %rax", "idx >= len?")
		write(w, "  jae __idx_oob")
		write(w, "  movq 24(%rbx), %rcx", "data ptr")
		write(w, "  shlq $4, %rax", "idx * 16")
		write(w, "  movq %r8, (%rcx,%rax)", "store elem tag")
		write(w, "  movq %rdx, 8(%rcx,%rax)", "store elem payload")
	case *ExprStmt:
		c.emitExpr(w, s.X)
		write(w, "  addq $16, %rsp", "Discard stmt result")
	case *IfStmt:
		c.emitIf(w, s)
	case *WhileStmt:
		c.emitWhile(w, s)
	case *ForStmt:
		c.emitFor(w, s)
	case *BreakStmt:
		if len(c.loopEndLabels) == 0 {
			c.errorAt(s.Line, s.Col, "break outside of loop")
		}
		lbl := c.loopEndLabels[len(c.loopEndLabels)-1]
		write(w, fmt.Sprintf("  jmp %s", lbl), "break")
	case *ContinueStmt:
		if len(c.loopContinueLabels) == 0 {
			c.errorAt(s.Line, s.Col, "continue outside of loop")
		}
		lbl := c.loopContinueLabels[len(c.loopContinueLabels)-1]
		write(w, fmt.Sprintf("  jmp %s", lbl), "continue")
	case *ReturnStmt:
		if c.curFunc == "" {
			c.errorAt(s.Line, s.Col, "return outside of function")
		}
		if s.Value != nil {
			c.emitExpr(w, s.Value)
			write(w, "  popq %rax", "Return payload")
			write(w, "  popq %rdx", "Return tag")
		} else {
			write(w, "  xorq %rdx, %rdx", "Tag = INT")
			write(w, "  xorq %rax, %rax", "Return 0")
		}
		write(w, fmt.Sprintf("  jmp .Lfn_ret_%s", c.curFunc), "return")
	}
}

func (c *Compiler) emitUserFuncs(w io.Writer) {
	for _, fn := range c.program.Funcs {
		locals := collectFuncLocals(fn)
		c.curFunc = fn.Name
		c.localOffsets = make(map[string]int, len(locals))
		for i, name := range locals {
			c.localOffsets[name] = -16 * (i + 1)
		}
		paramSet := map[string]bool{}
		for _, p := range fn.Params {
			paramSet[p] = true
		}
		localTypes := inferScopeTypes(fn.Body, paramSet)
		mergedTypes := make(map[string]int, len(c.globalTypes)+len(localTypes))
		for k, v := range c.globalTypes {
			if _, isLocal := c.localOffsets[k]; !isLocal {
				mergedTypes[k] = v
			}
		}
		for k, v := range localTypes {
			mergedTypes[k] = v
		}
		savedTypes := c.varTypes
		c.varTypes = mergedTypes
		savedEnd := c.loopEndLabels
		savedCont := c.loopContinueLabels
		c.loopEndLabels = nil
		c.loopContinueLabels = nil

		write(w, fmt.Sprintf("fn_%s:", fn.Name))
		write(w, "  pushq %rbp")
		write(w, "  movq %rsp, %rbp")
		frameSize := len(locals) * 16
		if frameSize > 0 {
			write(w, fmt.Sprintf("  subq $%d, %%rsp", frameSize), "Allocate local slots")
		}
		// Copy parameters from caller stack into local slots.
		// Caller pushed arg_0..arg_{K-1} (each 16B: tag at +8, payload at +0).
		// arg_i payload sits at 16 + 16*(K-1-i)(%rbp), tag at +8 above it.
		k := len(fn.Params)
		for i, p := range fn.Params {
			srcPayload := 16 + 16*(k-1-i)
			srcTag := srcPayload + 8
			dst := c.localOffsets[p]
			write(w, fmt.Sprintf("  movq %d(%%rbp), %%rax", srcTag), "Param tag "+p)
			write(w, fmt.Sprintf("  movq %%rax, %d(%%rbp)", dst))
			write(w, fmt.Sprintf("  movq %d(%%rbp), %%rax", srcPayload), "Param payload "+p)
			write(w, fmt.Sprintf("  movq %%rax, %d(%%rbp)", dst+8))
		}
		// Zero-initialize non-parameter locals to INT 0.
		for i := k; i < len(locals); i++ {
			dst := c.localOffsets[locals[i]]
			write(w, fmt.Sprintf("  movq $0, %d(%%rbp)", dst), "Init local "+locals[i])
			write(w, fmt.Sprintf("  movq $0, %d(%%rbp)", dst+8))
		}
		for _, st := range fn.Body {
			c.emitStmt(w, st)
		}
		write(w, "  xorq %rdx, %rdx", "Default return tag = INT")
		write(w, "  xorq %rax, %rax", "Default return 0")
		write(w, fmt.Sprintf(".Lfn_ret_%s:", fn.Name))
		write(w, "  movq %rbp, %rsp")
		write(w, "  popq %rbp")
		write(w, "  ret")
		write(w, "")

		c.loopEndLabels = savedEnd
		c.loopContinueLabels = savedCont
		c.varTypes = savedTypes
		c.curFunc = ""
		c.localOffsets = nil
	}
}

// emitPopTruthy pops a 16-byte tagged slot and sets RAX to 0 (falsy) or 1
// (truthy), leaving ZF set according to RAX.
// Truthiness: INT != 0, FLOAT != ±0.0, STR len != 0.
func (c *Compiler) emitPopTruthy(w io.Writer) {
	id := c.labelCnt
	c.labelCnt++
	write(w, "  popq %rax", "Pop payload")
	write(w, "  popq %r10", "Pop tag")
	write(w, "  testq %r10, %r10", "INT?")
	write(w, fmt.Sprintf("  jz .Ltr_check_%d", id))
	write(w, "  cmpq $1, %r10", "STR?")
	write(w, fmt.Sprintf("  je .Ltr_str_%d", id))
	write(w, "  cmpq $3, %r10", "ARRAY?")
	write(w, fmt.Sprintf("  je .Ltr_str_%d", id))
	write(w, "  shlq $1, %rax", "FLOAT: drop sign bit (+0.0/-0.0 -> 0)")
	write(w, fmt.Sprintf("  jmp .Ltr_check_%d", id))
	write(w, fmt.Sprintf(".Ltr_str_%d:", id))
	write(w, "  movq 8(%rax), %rax", "STR/ARRAY: len")
	write(w, fmt.Sprintf(".Ltr_check_%d:", id))
	write(w, "  testq %rax, %rax")
	write(w, "  setne %al")
	write(w, "  movzbq %al, %rax")
	write(w, "  testq %rax, %rax")
}

func (c *Compiler) emitPopCond(w io.Writer, cond Expr) {
	if inferExprType(cond, c.varTypes) == TagInt {
		write(w, "  popq %rax", "Pop int condition")
		write(w, "  addq $8, %rsp", "Discard INT tag")
		write(w, "  testq %rax, %rax")
		return
	}
	c.emitPopTruthy(w)
}

func (c *Compiler) emitWhile(w io.Writer, s *WhileStmt) {
	id := c.labelCnt
	c.labelCnt++
	topLabel := fmt.Sprintf(".Lwhile_top_%d", id)
	endLabel := fmt.Sprintf(".Lwhile_end_%d", id)
	write(w, topLabel+":")
	c.emitExpr(w, s.Cond)
	c.emitPopCond(w, s.Cond)
	write(w, fmt.Sprintf("  jz %s", endLabel), "False -> exit loop")
	c.loopContinueLabels = append(c.loopContinueLabels, topLabel)
	c.loopEndLabels = append(c.loopEndLabels, endLabel)
	for _, t := range s.Body {
		c.emitStmt(w, t)
	}
	c.loopContinueLabels = c.loopContinueLabels[:len(c.loopContinueLabels)-1]
	c.loopEndLabels = c.loopEndLabels[:len(c.loopEndLabels)-1]
	write(w, fmt.Sprintf("  jmp %s", topLabel), "Loop back")
	write(w, endLabel+":")
}

func (c *Compiler) emitFor(w io.Writer, s *ForStmt) {
	id := c.labelCnt
	c.labelCnt++
	topLabel := fmt.Sprintf(".Lfor_top_%d", id)
	postLabel := fmt.Sprintf(".Lfor_post_%d", id)
	endLabel := fmt.Sprintf(".Lfor_end_%d", id)
	if s.Init != nil {
		c.emitStmt(w, s.Init)
	}
	write(w, topLabel+":")
	if s.Cond != nil {
		c.emitExpr(w, s.Cond)
		c.emitPopCond(w, s.Cond)
		write(w, fmt.Sprintf("  jz %s", endLabel), "False -> exit loop")
	}
	c.loopContinueLabels = append(c.loopContinueLabels, postLabel)
	c.loopEndLabels = append(c.loopEndLabels, endLabel)
	for _, t := range s.Body {
		c.emitStmt(w, t)
	}
	c.loopContinueLabels = c.loopContinueLabels[:len(c.loopContinueLabels)-1]
	c.loopEndLabels = c.loopEndLabels[:len(c.loopEndLabels)-1]
	write(w, postLabel+":")
	if s.Post != nil {
		c.emitStmt(w, s.Post)
	}
	write(w, fmt.Sprintf("  jmp %s", topLabel), "Loop back")
	write(w, endLabel+":")
}

func (c *Compiler) emitIf(w io.Writer, s *IfStmt) {
	id := c.labelCnt
	c.labelCnt++
	c.emitExpr(w, s.Cond)
	c.emitPopCond(w, s.Cond)
	if len(s.Else) > 0 {
		write(w, fmt.Sprintf("  jz .Lif_else_%d", id), "False -> else")
		for _, t := range s.Then {
			c.emitStmt(w, t)
		}
		write(w, fmt.Sprintf("  jmp .Lif_end_%d", id), "End of if")
		write(w, fmt.Sprintf(".Lif_else_%d:", id))
		for _, t := range s.Else {
			c.emitStmt(w, t)
		}
		write(w, fmt.Sprintf(".Lif_end_%d:", id))
	} else {
		write(w, fmt.Sprintf("  jz .Lif_end_%d", id), "False -> skip then")
		for _, t := range s.Then {
			c.emitStmt(w, t)
		}
		write(w, fmt.Sprintf(".Lif_end_%d:", id))
	}
}

func (c *Compiler) emitExpr(w io.Writer, e Expr) {
	switch e := e.(type) {
	case *NumLit:
		write(w, "  pushq $0", "Tag = INT")
		write(w, fmt.Sprintf("  movq $%d, %%rax", e.Value), "Load number")
		write(w, "  pushq %rax", "Push value")
	case *FloatLit:
		bits := math.Float64bits(e.Value)
		write(w, "  pushq $2", "Tag = FLOAT")
		write(w, fmt.Sprintf("  movabsq $0x%x, %%rax", bits), fmt.Sprintf("Float bits: %g", e.Value))
		write(w, "  pushq %rax", "Push value")
	case *ArgRef:
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Index)
		write(w, "  popq %rdi", "idx -> arg1")
		write(w, "  popq %r10", "Pop tag")
		write(w, "  testq %r10, %r10", "Index == INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  call __arg_get", "argv[idx] -> heap obj ptr in RAX")
		write(w, "  pushq $1", "Tag = STR")
		write(w, "  pushq %rax", "Push heap obj ptr")
	case *NargExpr:
		if c.goos() == "windows" || c.goos() == "darwin" {
			write(w, "  movq argc_storage(%rip), %rax", "argc")
		} else {
			write(w, "  movq argv_base(%rip), %rax", "argv base")
			write(w, "  movq (%rax), %rax", "argc")
		}
		write(w, "  decq %rax", "Exclude program name")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax", "Push narg")
	case *VarRef:
		if off, ok := c.localOffsets[e.Name]; ok {
			write(w, fmt.Sprintf("  movq %d(%%rbp), %%rbx", off), "Load local tag "+e.Name)
			write(w, fmt.Sprintf("  movq %d(%%rbp), %%rax", off+8), "Load local payload "+e.Name)
			write(w, "  pushq %rbx", "Push tag")
			write(w, "  pushq %rax", "Push payload")
		} else {
			c.vars[e.Name] = true
			write(w, fmt.Sprintf("  movq var_%s(%%rip), %%rbx", e.Name), "Load tag")
			write(w, fmt.Sprintf("  movq var_%s+8(%%rip), %%rax", e.Name), "Load payload")
			write(w, "  pushq %rbx", "Push tag")
			write(w, "  pushq %rax", "Push payload")
		}
	case *CallExpr:
		c.emitCall(w, e)
	case *StrLit:
		idx := len(c.strLits)
		c.strLits = append(c.strLits, e.Value)
		write(w, "  pushq $1", "Tag = STR")
		write(w, fmt.Sprintf("  leaq .Lstr_%d(%%rip), %%rax", idx), "Heap obj ptr")
		write(w, "  pushq %rax", "Push payload")
	case *BinOp:
		c.emitBinOp(w, e)
	case *UnaryOp:
		c.emitUnaryOp(w, e)
	case *ArrayLit:
		c.usesArray = true
		c.usesPanic = true
		c.usesIdxOob = true
		write(w, fmt.Sprintf("  movq $%d, %%rdi", len(e.Elems)), "initial len")
		write(w, "  call __arr_new")
		write(w, "  pushq $3", "Tag = ARRAY")
		write(w, "  pushq %rax", "Push array obj")
		for i, el := range e.Elems {
			c.emitExpr(w, el)
			write(w, "  popq %rax", "elem payload")
			write(w, "  popq %rbx", "elem tag")
			write(w, "  movq 0(%rsp), %rcx", "array obj")
			write(w, "  movq 24(%rcx), %rdx", "data ptr")
			write(w, fmt.Sprintf("  movq %%rbx, %d(%%rdx)", i*16))
			write(w, fmt.Sprintf("  movq %%rax, %d(%%rdx)", i*16+8))
		}
	case *IndexExpr:
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesIdxOob = true
		c.emitExpr(w, e.Target)
		c.emitExpr(w, e.Index)
		write(w, "  popq %rax", "idx payload")
		write(w, "  popq %r9", "idx tag")
		write(w, "  popq %rbx", "arr payload")
		write(w, "  popq %r10", "arr tag")
		write(w, "  cmpq $3, %r10", "target == ARRAY?")
		write(w, "  jne __op_type_err")
		write(w, "  testq %r9, %r9", "idx == INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  testq %rax, %rax", "idx < 0?")
		write(w, "  js __idx_oob")
		write(w, "  cmpq 8(%rbx), %rax", "idx >= len?")
		write(w, "  jae __idx_oob")
		write(w, "  movq 24(%rbx), %rcx", "data ptr")
		write(w, "  shlq $4, %rax", "idx * 16")
		write(w, "  pushq (%rcx,%rax)", "elem tag")
		write(w, "  pushq 8(%rcx,%rax)", "elem payload")
	default:
		panic("unknown expr")
	}
}

// emitUnaryOp evaluates X, then dispatches at runtime: INT -> negq;
// FLOAT -> toggle sign bit; STR -> __op_type_err.
func (c *Compiler) emitUnaryOp(w io.Writer, e *UnaryOp) {
	if e.Op == TOK_NOT {
		c.emitExpr(w, e.X)
		c.emitPopTruthy(w)
		write(w, "  xorq $1, %rax", "Logical NOT")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	}
	if e.Op == TOK_BITNOT {
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.X)
		write(w, "  popq %rax", "X payload")
		write(w, "  popq %r10", "X tag")
		write(w, "  testq %r10, %r10", "INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  notq %rax", "Bitwise NOT")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	}
	if e.Op != TOK_MINUS {
		panic("unknown unary op")
	}
	c.emitExpr(w, e.X)
	write(w, "  popq %rax", "X payload")
	write(w, "  popq %r10", "X tag")

	id := c.labelCnt
	c.labelCnt++
	c.usesPanic = true
	c.usesOpTypeErr = true

	write(w, "  testq %r10, %r10", "INT?")
	write(w, fmt.Sprintf("  jz .Lneg_int_%d", id))
	write(w, "  cmpq $2, %r10", "FLOAT?")
	write(w, "  jne __op_type_err")
	write(w, "  btcq $63, %rax", "Toggle sign bit (float)")
	write(w, "  pushq $2", "Tag = FLOAT")
	write(w, "  pushq %rax")
	write(w, fmt.Sprintf("  jmp .Lneg_done_%d", id))
	write(w, fmt.Sprintf(".Lneg_int_%d:", id))
	write(w, "  negq %rax", "Negate integer")
	write(w, "  pushq $0", "Tag = INT")
	write(w, "  pushq %rax")
	write(w, fmt.Sprintf(".Lneg_done_%d:", id))
}

func (c *Compiler) emitCmpSet(w io.Writer, setcc, comment string) {
	write(w, "  cmpq %rax, %rbx", "Compare L vs R")
	write(w, "  "+setcc+" %al", comment)
	write(w, "  movzbq %al, %rax", "Zero-extend to 64-bit")
}

// emitBinOp evaluates L and R, then dispatches at runtime: both INT -> integer
// op; either FLOAT (and no STR) -> promote and FLOAT op; STR or FLOAT-with-%
// -> __op_type_err. Comparisons always produce INT (0/1); arithmetic produces
// FLOAT only on the promotion path.
func (c *Compiler) emitBinOp(w io.Writer, e *BinOp) {
	if e.Op == TOK_AND {
		id := c.labelCnt
		c.labelCnt++
		c.emitExpr(w, e.L)
		c.emitPopTruthy(w)
		write(w, fmt.Sprintf("  jz .Land_false_%d", id), "Short-circuit &&")
		c.emitExpr(w, e.R)
		c.emitPopTruthy(w)
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		write(w, fmt.Sprintf("  jmp .Land_done_%d", id))
		write(w, fmt.Sprintf(".Land_false_%d:", id))
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq $0", "False")
		write(w, fmt.Sprintf(".Land_done_%d:", id))
		return
	}
	if e.Op == TOK_OR {
		id := c.labelCnt
		c.labelCnt++
		c.emitExpr(w, e.L)
		c.emitPopTruthy(w)
		write(w, fmt.Sprintf("  jnz .Lor_true_%d", id), "Short-circuit ||")
		c.emitExpr(w, e.R)
		c.emitPopTruthy(w)
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		write(w, fmt.Sprintf("  jmp .Lor_done_%d", id))
		write(w, fmt.Sprintf(".Lor_true_%d:", id))
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq $1", "True")
		write(w, fmt.Sprintf(".Lor_done_%d:", id))
		return
	}
	c.emitExpr(w, e.L)
	c.emitExpr(w, e.R)

	lt := inferExprType(e.L, c.varTypes)
	rt := inferExprType(e.R, c.varTypes)
	// Fast path: statically known INT op INT -> skip runtime tag dispatch.
	if lt == TagInt && rt == TagInt {
		if e.Op == TOK_DIV || e.Op == TOK_MOD || e.Op == TOK_SHL || e.Op == TOK_SHR {
			c.usesPanic = true
		}
		write(w, "  popq %rax", "R payload (static INT)")
		write(w, "  addq $8, %rsp")
		write(w, "  popq %rbx", "L payload (static INT)")
		write(w, "  addq $8, %rsp")
		c.emitBinOpInt(w, e.Op)
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	}
	// Fast path: statically known numeric with at least one FLOAT.
	if (lt == TagFloat || rt == TagFloat) &&
		(lt == TagInt || lt == TagFloat) &&
		(rt == TagInt || rt == TagFloat) &&
		e.Op != TOK_MOD && e.Op != TOK_SHL && e.Op != TOK_SHR &&
		e.Op != TOK_BITAND && e.Op != TOK_BITOR && e.Op != TOK_BITXOR {
		isComparison := e.Op == TOK_EQ || e.Op == TOK_NE || e.Op == TOK_LT || e.Op == TOK_LE || e.Op == TOK_GT || e.Op == TOK_GE
		write(w, "  popq %rax", "R payload (static num)")
		write(w, "  addq $8, %rsp")
		write(w, "  popq %rbx", "L payload (static num)")
		write(w, "  addq $8, %rsp")
		if rt == TagInt {
			write(w, "  cvtsi2sd %rax, %xmm1")
		} else {
			write(w, "  movq %rax, %xmm1")
		}
		if lt == TagInt {
			write(w, "  cvtsi2sd %rbx, %xmm0")
		} else {
			write(w, "  movq %rbx, %xmm0")
		}
		if isComparison {
			c.emitFloatCmp(w, e.Op)
			write(w, "  pushq $0", "Tag = INT")
			write(w, "  pushq %rax")
		} else {
			c.emitFloatArith(w, e.Op)
			write(w, "  movq %xmm0, %rax")
			write(w, "  pushq $2", "Tag = FLOAT")
			write(w, "  pushq %rax")
		}
		return
	}

	c.emitBinOpFromStack(w, e.Op)
}

func (c *Compiler) emitBinOpFromStack(w io.Writer, op TokenType) {
	write(w, "  popq %rax", "R payload")
	write(w, "  popq %r9", "R tag")
	write(w, "  popq %rbx", "L payload")
	write(w, "  popq %r10", "L tag")

	id := c.labelCnt
	c.labelCnt++
	c.usesPanic = true
	c.usesOpTypeErr = true

	isComparison := false
	switch op {
	case TOK_EQ, TOK_NE, TOK_LT, TOK_LE, TOK_GT, TOK_GE:
		isComparison = true
	}

	write(w, "  testq %r9, %r9", "R == INT?")
	write(w, fmt.Sprintf("  jnz .Lbin_promote_%d", id))
	write(w, "  testq %r10, %r10", "L == INT?")
	write(w, fmt.Sprintf("  jnz .Lbin_promote_%d", id))
	c.emitBinOpInt(w, op)
	write(w, "  pushq $0", "Tag = INT")
	write(w, "  pushq %rax")
	write(w, fmt.Sprintf("  jmp .Lbin_done_%d", id))

	write(w, fmt.Sprintf(".Lbin_promote_%d:", id))
	if op == TOK_MOD {
		write(w, "  jmp __op_type_err", "% requires both INT")
	} else if op == TOK_SHL || op == TOK_SHR {
		write(w, "  jmp __op_type_err", "shift requires both INT")
	} else if op == TOK_BITAND || op == TOK_BITOR || op == TOK_BITXOR {
		write(w, "  jmp __op_type_err", "bitwise op requires both INT")
	} else {
		if op == TOK_PLUS || isComparison {
			write(w, "  cmpq $1, %r9")
			write(w, fmt.Sprintf("  jne .Lbin_not_str_%d", id))
			write(w, "  cmpq $1, %r10")
			write(w, "  jne __op_type_err")
			// Both STR: rbx = L, rax = R
			write(w, "  movq %rbx, %rdi")
			write(w, "  movq %rax, %rsi")
			if op == TOK_PLUS {
				c.usesStrConcat = true
				write(w, "  call __str_concat", "L + R")
				write(w, "  pushq $1", "Tag = STR")
				write(w, "  pushq %rax")
			} else {
				c.usesStrCmp = true
				write(w, "  call __str_cmp", "cmp(L, R)")
				write(w, "  cmpq $0, %rax")
				var setcc string
				switch op {
				case TOK_EQ:
					setcc = "sete"
				case TOK_NE:
					setcc = "setne"
				case TOK_LT:
					setcc = "setl"
				case TOK_LE:
					setcc = "setle"
				case TOK_GT:
					setcc = "setg"
				case TOK_GE:
					setcc = "setge"
				}
				write(w, "  "+setcc+" %al")
				write(w, "  movzbq %al, %rax")
				write(w, "  pushq $0", "Tag = INT")
				write(w, "  pushq %rax")
			}
			write(w, fmt.Sprintf("  jmp .Lbin_done_%d", id))
			write(w, fmt.Sprintf(".Lbin_not_str_%d:", id))
		}
		write(w, "  cmpq $1, %r9")
		write(w, "  je __op_type_err")
		write(w, "  cmpq $2, %r9")
		write(w, "  ja __op_type_err")
		write(w, "  cmpq $1, %r10")
		write(w, "  je __op_type_err")
		write(w, "  cmpq $2, %r10")
		write(w, "  ja __op_type_err")
		write(w, "  testq %r9, %r9")
		write(w, fmt.Sprintf("  jnz .Lbin_R_flt_%d", id))
		write(w, "  cvtsi2sd %rax, %xmm1", "promote R")
		write(w, fmt.Sprintf("  jmp .Lbin_R_done_%d", id))
		write(w, fmt.Sprintf(".Lbin_R_flt_%d:", id))
		write(w, "  movq %rax, %xmm1")
		write(w, fmt.Sprintf(".Lbin_R_done_%d:", id))
		write(w, "  testq %r10, %r10")
		write(w, fmt.Sprintf("  jnz .Lbin_L_flt_%d", id))
		write(w, "  cvtsi2sd %rbx, %xmm0", "promote L")
		write(w, fmt.Sprintf("  jmp .Lbin_L_done_%d", id))
		write(w, fmt.Sprintf(".Lbin_L_flt_%d:", id))
		write(w, "  movq %rbx, %xmm0")
		write(w, fmt.Sprintf(".Lbin_L_done_%d:", id))
		if isComparison {
			c.emitFloatCmp(w, op)
			write(w, "  pushq $0", "Tag = INT")
			write(w, "  pushq %rax")
		} else {
			c.emitFloatArith(w, op)
			write(w, "  movq %xmm0, %rax")
			write(w, "  pushq $2", "Tag = FLOAT")
			write(w, "  pushq %rax")
		}
	}
	write(w, fmt.Sprintf(".Lbin_done_%d:", id))
}

func (c *Compiler) emitBinOpInt(w io.Writer, op TokenType) {
	switch op {
	case TOK_PLUS:
		write(w, "  addq %rbx, %rax")
	case TOK_MINUS:
		write(w, "  subq %rax, %rbx")
		write(w, "  movq %rbx, %rax")
	case TOK_MUL:
		write(w, "  imulq %rbx, %rax")
	case TOK_DIV:
		write(w, "  movq %rax, %rcx")
		write(w, "  testq %rcx, %rcx")
		write(w, "  jz __div_zero")
		write(w, "  movq %rbx, %rax")
		write(w, "  cqto")
		write(w, "  idivq %rcx")
	case TOK_MOD:
		write(w, "  movq %rax, %rcx")
		write(w, "  testq %rcx, %rcx")
		write(w, "  jz __div_zero")
		write(w, "  movq %rbx, %rax")
		write(w, "  cqto")
		write(w, "  idivq %rcx")
		write(w, "  movq %rdx, %rax")
	case TOK_SHL:
		c.usesNegShift = true
		id := c.labelCnt
		c.labelCnt++
		write(w, "  movq %rax, %rcx", "shift count -> rcx")
		write(w, "  testq %rcx, %rcx", "shift count < 0?")
		write(w, "  js __neg_shift")
		write(w, "  cmpq $64, %rcx", "shift count >= 64?")
		write(w, fmt.Sprintf("  jae .Lshl_zero_%d", id))
		write(w, "  shlq %cl, %rbx", "L << R")
		write(w, "  movq %rbx, %rax")
		write(w, fmt.Sprintf("  jmp .Lshl_done_%d", id))
		write(w, fmt.Sprintf(".Lshl_zero_%d:", id))
		write(w, "  xorq %rax, %rax")
		write(w, fmt.Sprintf(".Lshl_done_%d:", id))
	case TOK_SHR:
		c.usesNegShift = true
		id := c.labelCnt
		c.labelCnt++
		write(w, "  movq %rax, %rcx", "shift count -> rcx")
		write(w, "  testq %rcx, %rcx", "shift count < 0?")
		write(w, "  js __neg_shift")
		write(w, "  cmpq $64, %rcx", "shift count >= 64?")
		write(w, fmt.Sprintf("  jae .Lshr_clamp_%d", id))
		write(w, "  sarq %cl, %rbx", "L >> R (arithmetic)")
		write(w, "  movq %rbx, %rax")
		write(w, fmt.Sprintf("  jmp .Lshr_done_%d", id))
		write(w, fmt.Sprintf(".Lshr_clamp_%d:", id))
		write(w, "  sarq $63, %rbx", "Sign-fill for shift >= 64")
		write(w, "  movq %rbx, %rax")
		write(w, fmt.Sprintf(".Lshr_done_%d:", id))
	case TOK_BITAND:
		write(w, "  andq %rbx, %rax", "L & R")
	case TOK_BITOR:
		write(w, "  orq %rbx, %rax", "L | R")
	case TOK_BITXOR:
		write(w, "  xorq %rbx, %rax", "L ^ R")
	case TOK_EQ:
		c.emitCmpSet(w, "sete", "L == R")
	case TOK_NE:
		c.emitCmpSet(w, "setne", "L != R")
	case TOK_LT:
		c.emitCmpSet(w, "setl", "L < R")
	case TOK_LE:
		c.emitCmpSet(w, "setle", "L <= R")
	case TOK_GT:
		c.emitCmpSet(w, "setg", "L > R")
	case TOK_GE:
		c.emitCmpSet(w, "setge", "L >= R")
	}
}

func (c *Compiler) emitFloatArith(w io.Writer, op TokenType) {
	switch op {
	case TOK_PLUS:
		write(w, "  addsd %xmm1, %xmm0")
	case TOK_MINUS:
		write(w, "  subsd %xmm1, %xmm0")
	case TOK_MUL:
		write(w, "  mulsd %xmm1, %xmm0")
	case TOK_DIV:
		write(w, "  divsd %xmm1, %xmm0")
	}
}

func (c *Compiler) emitFloatCmp(w io.Writer, op TokenType) {
	write(w, "  ucomisd %xmm1, %xmm0", "Compare L vs R")
	setcc := ""
	switch op {
	case TOK_EQ:
		setcc = "sete"
	case TOK_NE:
		setcc = "setne"
	case TOK_LT:
		setcc = "setb"
	case TOK_LE:
		setcc = "setbe"
	case TOK_GT:
		setcc = "seta"
	case TOK_GE:
		setcc = "setae"
	}
	write(w, "  "+setcc+" %al")
	write(w, "  movzbq %al, %rax")
}

func (c *Compiler) emitCall(w io.Writer, e *CallExpr) {
	switch e.Name {
	case "int":
		if len(e.Args) != 1 {
			panic(fmt.Sprintf("int takes 1 arg, got %d", len(e.Args)))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rax", "Pop payload")
		write(w, "  popq %rbx", "Pop tag")
		id := c.labelCnt
		c.labelCnt++
		write(w, "  testq %rbx, %rbx", "Already INT?")
		write(w, fmt.Sprintf("  jz .Lto_int_done_%d", id))
		write(w, "  cmpq $2, %rbx", "FLOAT?")
		write(w, fmt.Sprintf("  je .Lto_int_float_%d", id))
		write(w, "  cmpq $1, %rbx", "STR?")
		write(w, "  jne __op_type_err")
		write(w, "  movq 8(%rax), %rsi", "STR: len")
		write(w, "  leaq 16(%rax), %rdi", "STR: ptr")
		write(w, "  call __str_to_int")
		write(w, fmt.Sprintf("  jmp .Lto_int_done_%d", id))
		write(w, fmt.Sprintf(".Lto_int_float_%d:", id))
		write(w, "  movq %rax, %xmm0")
		write(w, "  cvttsd2si %xmm0, %rax", "truncate")
		write(w, fmt.Sprintf(".Lto_int_done_%d:", id))
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	case "float":
		if len(e.Args) != 1 {
			panic(fmt.Sprintf("float takes 1 arg, got %d", len(e.Args)))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rax", "Pop payload")
		write(w, "  popq %rbx", "Pop tag")
		id := c.labelCnt
		c.labelCnt++
		write(w, "  cmpq $2, %rbx", "Already FLOAT?")
		write(w, fmt.Sprintf("  je .Lto_flt_done_%d", id))
		write(w, "  testq %rbx, %rbx", "INT?")
		write(w, fmt.Sprintf("  je .Lto_flt_int_%d", id))
		write(w, "  cmpq $1, %rbx", "STR?")
		write(w, "  jne __op_type_err")
		write(w, "  movq 8(%rax), %rsi", "STR: len")
		write(w, "  leaq 16(%rax), %rdi", "STR: ptr")
		write(w, "  call __str_to_float")
		write(w, "  movq %xmm0, %rax")
		write(w, fmt.Sprintf("  jmp .Lto_flt_done_%d", id))
		write(w, fmt.Sprintf(".Lto_flt_int_%d:", id))
		write(w, "  cvtsi2sd %rax, %xmm0")
		write(w, "  movq %xmm0, %rax")
		write(w, fmt.Sprintf(".Lto_flt_done_%d:", id))
		write(w, "  pushq $2", "Tag = FLOAT")
		write(w, "  pushq %rax")
		return
	case "str":
		if len(e.Args) != 1 {
			panic(fmt.Sprintf("str takes 1 arg, got %d", len(e.Args)))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rax", "Pop payload")
		write(w, "  popq %rbx", "Pop tag")
		id := c.labelCnt
		c.labelCnt++
		write(w, "  cmpq $1, %rbx", "Already STR?")
		write(w, fmt.Sprintf("  je .Lto_str_done_%d", id))
		write(w, "  cmpq $2, %rbx", "FLOAT?")
		write(w, fmt.Sprintf("  je .Lto_str_float_%d", id))
		write(w, "  testq %rbx, %rbx", "INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  movq %rax, %rdi", "INT: value -> arg1")
		write(w, "  call __int_to_str")
		write(w, fmt.Sprintf("  jmp .Lto_str_done_%d", id))
		write(w, fmt.Sprintf(".Lto_str_float_%d:", id))
		write(w, "  movq %rax, %xmm0")
		write(w, "  call __float_to_str")
		write(w, fmt.Sprintf(".Lto_str_done_%d:", id))
		write(w, "  pushq $1", "Tag = STR")
		write(w, "  pushq %rax")
		return
	case "len":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "len takes 1 arg, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		id := c.labelCnt
		c.labelCnt++
		write(w, "  popq %rax", "Pop heap obj ptr")
		write(w, "  popq %r10", "Pop tag")
		write(w, "  cmpq $1, %r10", "Tag == STR?")
		write(w, fmt.Sprintf("  je .Llen_ok_%d", id))
		write(w, "  cmpq $3, %r10", "Tag == ARRAY?")
		write(w, "  jne __op_type_err")
		write(w, fmt.Sprintf(".Llen_ok_%d:", id))
		write(w, "  movq 8(%rax), %rax", "len from header")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax", "Push len")
		return
	case "rand":
		if len(e.Args) != 0 {
			c.errorAt(e.Line, e.Col, "rand takes 0 args, got %d", len(e.Args))
		}
		c.usesRand = true
		write(w, "  call __rand", "Random 63-bit int")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax", "Push value")
		return
	case "abs":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "abs takes 1 arg, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rax", "X payload")
		write(w, "  popq %r10", "X tag")
		id := c.labelCnt
		c.labelCnt++
		write(w, "  testq %r10, %r10", "INT?")
		write(w, fmt.Sprintf("  jz .Labs_int_%d", id))
		write(w, "  cmpq $2, %r10", "FLOAT?")
		write(w, "  jne __op_type_err")
		write(w, "  btrq $63, %rax", "Clear sign bit (float abs)")
		write(w, "  pushq $2", "Tag = FLOAT")
		write(w, "  pushq %rax")
		write(w, fmt.Sprintf("  jmp .Labs_done_%d", id))
		write(w, fmt.Sprintf(".Labs_int_%d:", id))
		write(w, "  testq %rax, %rax")
		write(w, fmt.Sprintf("  jns .Labs_int_done_%d", id))
		write(w, "  negq %rax")
		write(w, fmt.Sprintf(".Labs_int_done_%d:", id))
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		write(w, fmt.Sprintf(".Labs_done_%d:", id))
		return
	case "min", "max":
		if len(e.Args) != 2 {
			c.errorAt(e.Line, e.Col, "%s takes 2 args, got %d", e.Name, len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		c.emitExpr(w, e.Args[1])
		write(w, "  popq %rax", "B payload")
		write(w, "  popq %r9", "B tag")
		write(w, "  popq %rbx", "A payload")
		write(w, "  popq %r10", "A tag")
		id := c.labelCnt
		c.labelCnt++
		write(w, "  testq %r9, %r9")
		write(w, fmt.Sprintf("  jnz .Lmm_flt_%d", id))
		write(w, "  testq %r10, %r10")
		write(w, fmt.Sprintf("  jnz .Lmm_flt_%d", id))
		// Both INT: rbx = A, rax = B
		write(w, "  cmpq %rax, %rbx")
		if e.Name == "min" {
			write(w, "  cmovlq %rbx, %rax", "A < B -> A")
		} else {
			write(w, "  cmovgq %rbx, %rax", "A > B -> A")
		}
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		write(w, fmt.Sprintf("  jmp .Lmm_done_%d", id))
		write(w, fmt.Sprintf(".Lmm_flt_%d:", id))
		write(w, "  cmpq $1, %r9")
		write(w, "  je __op_type_err")
		write(w, "  cmpq $2, %r9")
		write(w, "  ja __op_type_err")
		write(w, "  cmpq $1, %r10")
		write(w, "  je __op_type_err")
		write(w, "  cmpq $2, %r10")
		write(w, "  ja __op_type_err")
		write(w, "  testq %r9, %r9")
		write(w, fmt.Sprintf("  jnz .Lmm_b_flt_%d", id))
		write(w, "  cvtsi2sd %rax, %xmm1")
		write(w, fmt.Sprintf("  jmp .Lmm_b_done_%d", id))
		write(w, fmt.Sprintf(".Lmm_b_flt_%d:", id))
		write(w, "  movq %rax, %xmm1")
		write(w, fmt.Sprintf(".Lmm_b_done_%d:", id))
		write(w, "  testq %r10, %r10")
		write(w, fmt.Sprintf("  jnz .Lmm_a_flt_%d", id))
		write(w, "  cvtsi2sd %rbx, %xmm0")
		write(w, fmt.Sprintf("  jmp .Lmm_a_done_%d", id))
		write(w, fmt.Sprintf(".Lmm_a_flt_%d:", id))
		write(w, "  movq %rbx, %xmm0")
		write(w, fmt.Sprintf(".Lmm_a_done_%d:", id))
		if e.Name == "min" {
			write(w, "  minsd %xmm1, %xmm0")
		} else {
			write(w, "  maxsd %xmm1, %xmm0")
		}
		write(w, "  movq %xmm0, %rax")
		write(w, "  pushq $2", "Tag = FLOAT")
		write(w, "  pushq %rax")
		write(w, fmt.Sprintf(".Lmm_done_%d:", id))
		return
	case "sqrt":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "sqrt takes 1 arg, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesSqrtNeg = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rax", "X payload")
		write(w, "  popq %r10", "X tag")
		id := c.labelCnt
		c.labelCnt++
		write(w, "  testq %r10, %r10", "INT?")
		write(w, fmt.Sprintf("  jz .Lsqrt_int_%d", id))
		write(w, "  cmpq $2, %r10", "FLOAT?")
		write(w, "  jne __op_type_err")
		write(w, "  movq %rax, %xmm0")
		write(w, fmt.Sprintf("  jmp .Lsqrt_chk_%d", id))
		write(w, fmt.Sprintf(".Lsqrt_int_%d:", id))
		write(w, "  cvtsi2sd %rax, %xmm0")
		write(w, fmt.Sprintf(".Lsqrt_chk_%d:", id))
		write(w, "  pxor %xmm1, %xmm1", "0.0")
		write(w, "  ucomisd %xmm1, %xmm0", "x < 0.0?")
		write(w, "  jb __sqrt_neg")
		write(w, "  sqrtsd %xmm0, %xmm0")
		write(w, "  movq %xmm0, %rax")
		write(w, "  pushq $2", "Tag = FLOAT")
		write(w, "  pushq %rax")
		return
	case "floor", "ceil":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "%s takes 1 arg, got %d", e.Name, len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rax", "X payload")
		write(w, "  popq %r10", "X tag")
		id := c.labelCnt
		c.labelCnt++
		write(w, "  testq %r10, %r10", "INT?")
		write(w, fmt.Sprintf("  jz .Lfc_done_%d", id))
		write(w, "  cmpq $2, %r10", "FLOAT?")
		write(w, "  jne __op_type_err")
		write(w, "  movq %rax, %xmm0")
		write(w, "  cvttsd2si %xmm0, %rax", "truncate toward 0")
		write(w, "  cvtsi2sd %rax, %xmm1")
		write(w, "  ucomisd %xmm1, %xmm0")
		if e.Name == "floor" {
			write(w, fmt.Sprintf("  jae .Lfc_done_%d", id))
			write(w, "  decq %rax", "floor adjustment for negative frac")
		} else {
			write(w, fmt.Sprintf("  jbe .Lfc_done_%d", id))
			write(w, "  incq %rax", "ceil adjustment for positive frac")
		}
		write(w, fmt.Sprintf(".Lfc_done_%d:", id))
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	case "substr":
		if len(e.Args) != 2 && len(e.Args) != 3 {
			c.errorAt(e.Line, e.Col, "substr takes 2 or 3 args, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesStrSubstr = true
		c.emitExpr(w, e.Args[0])
		c.emitExpr(w, e.Args[1])
		if len(e.Args) == 3 {
			c.emitExpr(w, e.Args[2])
			write(w, "  popq %rdx", "length payload")
			write(w, "  popq %r8", "length tag")
			write(w, "  testq %r8, %r8", "length == INT?")
			write(w, "  jnz __op_type_err")
		}
		write(w, "  popq %rsi", "start payload")
		write(w, "  popq %r9", "start tag")
		write(w, "  popq %rdi", "s payload")
		write(w, "  popq %r10", "s tag")
		write(w, "  cmpq $1, %r10", "s == STR?")
		write(w, "  jne __op_type_err")
		write(w, "  testq %r9, %r9", "start == INT?")
		write(w, "  jnz __op_type_err")
		if len(e.Args) == 2 {
			write(w, "  movq 8(%rdi), %rdx", "default length = len(s)")
		}
		write(w, "  call __str_substr")
		write(w, "  pushq $1", "Tag = STR")
		write(w, "  pushq %rax")
		return
	case "index":
		if len(e.Args) != 2 {
			c.errorAt(e.Line, e.Col, "index takes 2 args, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesStrIndex = true
		c.emitExpr(w, e.Args[0])
		c.emitExpr(w, e.Args[1])
		write(w, "  popq %rsi", "sub payload")
		write(w, "  popq %r9", "sub tag")
		write(w, "  popq %rdi", "s payload")
		write(w, "  popq %r10", "s tag")
		write(w, "  cmpq $1, %r10", "s == STR?")
		write(w, "  jne __op_type_err")
		write(w, "  cmpq $1, %r9", "sub == STR?")
		write(w, "  jne __op_type_err")
		write(w, "  call __str_index")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	case "byte":
		if len(e.Args) != 2 {
			c.errorAt(e.Line, e.Col, "byte takes 2 args, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesIdxOob = true
		c.emitExpr(w, e.Args[0])
		c.emitExpr(w, e.Args[1])
		write(w, "  popq %rax", "idx payload")
		write(w, "  popq %r9", "idx tag")
		write(w, "  popq %rbx", "s payload")
		write(w, "  popq %r10", "s tag")
		write(w, "  cmpq $1, %r10", "s == STR?")
		write(w, "  jne __op_type_err")
		write(w, "  testq %r9, %r9", "idx == INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  testq %rax, %rax", "idx < 0?")
		write(w, "  js __idx_oob")
		write(w, "  cmpq 8(%rbx), %rax", "idx >= len(s)?")
		write(w, "  jae __idx_oob")
		write(w, "  movzbq 16(%rbx,%rax,1), %rax", "s[idx]")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	case "chr":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "chr takes 1 arg, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesChr = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rdi", "codepoint payload")
		write(w, "  popq %r10", "tag")
		write(w, "  testq %r10, %r10", "INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  call __chr")
		write(w, "  pushq $1", "Tag = STR")
		write(w, "  pushq %rax")
		return
	case "readline":
		if len(e.Args) != 0 {
			c.errorAt(e.Line, e.Col, "readline takes 0 args, got %d", len(e.Args))
		}
		c.usesReadline = true
		write(w, "  call __readline")
		write(w, "  pushq $1", "Tag = STR")
		write(w, "  pushq %rax")
		return
	case "read_file":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "read_file takes 1 arg, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesIOErr = true
		c.usesReadFile = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rdi", "path obj")
		write(w, "  popq %r10", "path tag")
		write(w, "  cmpq $1, %r10", "STR?")
		write(w, "  jne __op_type_err")
		write(w, "  call __read_file")
		write(w, "  pushq $1", "Tag = STR")
		write(w, "  pushq %rax")
		return
	case "write_file":
		if len(e.Args) != 2 {
			c.errorAt(e.Line, e.Col, "write_file takes 2 args, got %d", len(e.Args))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesIOErr = true
		c.usesWriteFile = true
		c.emitExpr(w, e.Args[0])
		c.emitExpr(w, e.Args[1])
		write(w, "  popq %rsi", "content obj")
		write(w, "  popq %r9", "content tag")
		write(w, "  popq %rdi", "path obj")
		write(w, "  popq %r10", "path tag")
		write(w, "  cmpq $1, %r10", "path == STR?")
		write(w, "  jne __op_type_err")
		write(w, "  cmpq $1, %r9", "content == STR?")
		write(w, "  jne __op_type_err")
		write(w, "  call __write_file")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	case "array":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "array takes 1 arg, got %d", len(e.Args))
		}
		c.usesArray = true
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesIdxOob = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rdi", "len payload")
		write(w, "  popq %r10", "len tag")
		write(w, "  testq %r10, %r10", "INT?")
		write(w, "  jnz __op_type_err")
		write(w, "  call __arr_new")
		write(w, "  pushq $3", "Tag = ARRAY")
		write(w, "  pushq %rax")
		return
	case "push":
		if len(e.Args) != 2 {
			c.errorAt(e.Line, e.Col, "push takes 2 args, got %d", len(e.Args))
		}
		c.usesArray = true
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		c.emitExpr(w, e.Args[1])
		write(w, "  popq %rdx", "val payload")
		write(w, "  popq %rsi", "val tag")
		write(w, "  popq %rdi", "arr payload")
		write(w, "  popq %r10", "arr tag")
		write(w, "  cmpq $3, %r10", "ARRAY?")
		write(w, "  jne __op_type_err")
		write(w, "  call __arr_push")
		write(w, "  pushq $0", "Tag = INT")
		write(w, "  pushq %rax")
		return
	case "pop":
		if len(e.Args) != 1 {
			c.errorAt(e.Line, e.Col, "pop takes 1 arg, got %d", len(e.Args))
		}
		c.usesArray = true
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.usesIdxOob = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rdi", "arr payload")
		write(w, "  popq %r10", "arr tag")
		write(w, "  cmpq $3, %r10", "ARRAY?")
		write(w, "  jne __op_type_err")
		write(w, "  call __arr_pop")
		write(w, "  pushq %rdx", "elem tag")
		write(w, "  pushq %rax", "elem payload")
		return
	case "panic":
		if len(e.Args) != 1 {
			panic(fmt.Sprintf("panic takes 1 arg, got %d", len(e.Args)))
		}
		c.usesPanic = true
		c.usesOpTypeErr = true
		c.emitExpr(w, e.Args[0])
		write(w, "  popq %rax", "Pop heap obj ptr")
		write(w, "  popq %r10", "Pop tag")
		write(w, "  cmpq $1, %r10", "Tag == STR?")
		write(w, "  jne __op_type_err")
		if c.goos() == "windows" {
			write(w, "  movq 8(%rax), %rdx", "len -> arg2")
			write(w, "  leaq 16(%rax), %rcx", "bytes -> arg1")
		} else {
			write(w, "  movq 8(%rax), %rsi", "len -> arg2")
			write(w, "  leaq 16(%rax), %rdi", "bytes -> arg1")
		}
		write(w, "  call __panic", "Panic (no return)")
		write(w, "  pushq $0", "Tag = INT (unreachable)")
		write(w, "  pushq $0", "Dummy result")
		return
	case "print", "println":
		isPrintln := e.Name == "println"
		if len(e.Args) == 0 {
			if isPrintln {
				c.usesPrintStr = true
				c.emitPrintNl(w)
			}
			write(w, "  pushq $0", "Tag = INT")
			write(w, "  pushq $0", "Dummy result")
			return
		}
		for i, arg := range e.Args {
			if i > 0 {
				write(w, "  addq $16, %rsp", "Discard previous arg result")
				if isPrintln {
					c.usesPrintStr = true
					c.emitPrintSpace(w)
				}
			}
			if str, ok := arg.(*StrLit); ok {
				idx := len(c.strLits)
				c.strLits = append(c.strLits, str.Value)
				c.usesPrintStr = true
				label := fmt.Sprintf(".Lstr_%d", idx)
				c.emitPrintStrCall(w, label, len(str.Value))
				write(w, "  pushq $0", "Tag = INT")
				write(w, "  pushq $0", "Dummy result")
			} else {
				c.emitDynamicPrint(w, arg, false)
			}
		}
		if isPrintln {
			c.usesPrintStr = true
			c.emitPrintNl(w)
		}
		return
	default:
		if fn, ok := c.funcs[e.Name]; ok {
			if len(e.Args) != len(fn.Params) {
				c.errorAt(e.Line, e.Col, "%s takes %d args, got %d", e.Name, len(fn.Params), len(e.Args))
			}
			for _, arg := range e.Args {
				c.emitExpr(w, arg)
			}
			write(w, fmt.Sprintf("  call fn_%s", fn.Name))
			if len(e.Args) > 0 {
				write(w, fmt.Sprintf("  addq $%d, %%rsp", len(e.Args)*16), "Pop args")
			}
			write(w, "  pushq %rdx", "Push return tag")
			write(w, "  pushq %rax", "Push return payload")
			return
		}
		c.errorAt(e.Line, e.Col, "unknown function: %s", e.Name)
	}
}

// emitDynamicPrint evaluates the single argument, pops the tagged slot, then
// dispatches at runtime: INT routes to __print_int(value); STR routes to
// __print_str(bytes_ptr, len) via the heap header; FLOAT routes to
// __print_float(double in xmm0) which renders [-]int.<6digits> through
// __print_str.
func (c *Compiler) emitDynamicPrint(w io.Writer, arg Expr, isPrintln bool) {
	c.usesPrint = true
	c.usesPrintStr = true
	c.usesPrintFloat = true
	c.emitExpr(w, arg)
	write(w, "  popq %rsi", "Pop payload")
	write(w, "  popq %rdi", "Pop tag")
	write(w, "  call __print_val", "Print tagged value")
	write(w, "  pushq $0", "Tag = INT")
	write(w, "  pushq %rax", "Push result")
	if isPrintln {
		c.emitPrintNl(w)
	}
}

func (c *Compiler) emitPrintStrCall(w io.Writer, label string, length int) {
	if c.goos() == "windows" {
		write(w, fmt.Sprintf("  leaq %s+16(%%rip), %%rcx", label), "Bytes ptr (skip header)")
		write(w, fmt.Sprintf("  movq $%d, %%rdx", length), "Length")
	} else {
		write(w, fmt.Sprintf("  leaq %s+16(%%rip), %%rdi", label), "Bytes ptr (skip header)")
		write(w, fmt.Sprintf("  movq $%d, %%rsi", length), "Length")
	}
	write(w, "  call __print_str", "Print string")
}

func (c *Compiler) emitPrintNl(w io.Writer) {
	if c.goos() == "windows" {
		write(w, "  leaq .Lnl(%rip), %rcx", "Newline ptr")
		write(w, "  movq $1, %rdx", "Length 1")
	} else {
		write(w, "  leaq .Lnl(%rip), %rdi", "Newline ptr")
		write(w, "  movq $1, %rsi", "Length 1")
	}
	write(w, "  call __print_str", "Print newline")
}

func (c *Compiler) emitPrintSpace(w io.Writer) {
	if c.goos() == "windows" {
		write(w, "  leaq .Lsp(%rip), %rcx", "Space ptr")
		write(w, "  movq $1, %rdx", "Length 1")
	} else {
		write(w, "  leaq .Lsp(%rip), %rdi", "Space ptr")
		write(w, "  movq $1, %rsi", "Length 1")
	}
	write(w, "  call __print_str", "Print space")
}

func (c *Compiler) emitBssVars(w io.Writer) {
	for name := range c.vars {
		write(w, fmt.Sprintf("var_%s:", name))
		write(w, ".space 16", "Variable storage (tag + payload)")
	}
}

func (c *Compiler) compileLinux(w io.Writer) error {
	write(w, ".text")
	write(w, ".globl _start")
	write(w, "")
	write(w, "_start:")
	if c.usesArg {
		write(w, "  movq %rsp, argv_base(%rip)", "Save argv base")
	}
	c.emitProgram(w)
	write(w, "  movq $60, %rax", "Syscall: exit")
	write(w, "  xorq %rdi, %rdi", "Exit code: 0")
	write(w, "  syscall", "Call kernel")
	write(w, "")
	c.emitUserFuncs(w)
	c.emitStrToInt(w)
	c.emitStrToFloat(w)
	c.emitArgGet(w)
	c.emitArgOob(w)
	c.emitPanic(w)
	c.emitAlloc(w)
	c.emitIntToStr(w)
	c.emitFloatRender(w)
	c.emitFloatToStr(w)
	c.emitPrintln(w)
	c.emitPrintFloat(w)
	c.emitPrintlnStr(w)
	c.emitPrintVal(w)
	c.emitStrHelpers(w)
	c.emitArrayHelpers(w)
	c.emitIOHelpers(w)
	c.emitRand(w)
	c.emitData(w)
	write(w, ".bss")
	if c.usesArg {
		write(w, "argv_base:")
		write(w, ".space 8", "Saved initial RSP (argc/argv)")
	}
	if c.usesPrint || c.usesFloatRender() {
		write(w, "buffer:")
		write(w, fmt.Sprintf(".space %d", numericBufSize()), "buffer for number")
	}
	c.emitHeapBss(w)
	c.emitBssVars(w)
	return nil
}

func (c *Compiler) compileDarwin(w io.Writer) error {
	write(w, ".text")
	write(w, ".globl _main")
	write(w, "")
	write(w, "_main:")
	write(w, "  pushq %rbp", "Align stack to 16B")
	write(w, "  movq %rsp, %rbp")
	if c.usesArg {
		write(w, "  movq %rdi, argc_storage(%rip)", "Save argc")
		write(w, "  movq %rsi, argv_ptr(%rip)", "Save argv")
	}
	c.emitProgram(w)
	write(w, "  xorq %rdi, %rdi", "Exit code 0")
	write(w, "  call _exit")
	write(w, "")
	c.emitUserFuncs(w)
	c.emitStrToInt(w)
	c.emitStrToFloat(w)
	c.emitArgGet(w)
	c.emitArgOob(w)
	c.emitPanic(w)
	c.emitAlloc(w)
	c.emitIntToStr(w)
	c.emitFloatRender(w)
	c.emitFloatToStr(w)
	c.emitPrintln(w)
	c.emitPrintFloat(w)
	c.emitPrintlnStr(w)
	c.emitPrintVal(w)
	c.emitStrHelpers(w)
	c.emitArrayHelpers(w)
	c.emitIOHelpers(w)
	c.emitRand(w)
	c.emitData(w)
	write(w, ".bss")
	if c.usesPrint || c.usesFloatRender() {
		write(w, "buffer:")
		write(w, fmt.Sprintf(".space %d", numericBufSize()), "buffer for number")
	}
	if c.usesArg {
		write(w, "argv_ptr:")
		write(w, ".space 8", "char** argv")
		write(w, "argc_storage:")
		write(w, ".space 8", "int argc")
	}
	c.emitHeapBss(w)
	c.emitBssVars(w)
	return nil
}

func (c *Compiler) compileWindows(w io.Writer) error {
	write(w, ".text")
	write(w, ".globl main")
	write(w, "")
	write(w, "main:")
	write(w, "  subq $56, %rsp", "Shadow space + alignment")
	if c.usesPrintStr {
		write(w, "  movq $65001, %rcx", "CP_UTF8")
		write(w, "  call SetConsoleOutputCP", "Switch console to UTF-8")
	}
	c.emitWindowsArgvPreamble(w)
	c.emitProgram(w)
	write(w, "  xorq %rcx, %rcx", "Exit code 0")
	write(w, "  call ExitProcess", "Exit")
	write(w, "")
	c.emitUserFuncs(w)
	c.emitStrToInt(w)
	c.emitStrToFloat(w)
	c.emitArgGet(w)
	c.emitArgOob(w)
	c.emitPanic(w)
	c.emitAlloc(w)
	c.emitIntToStr(w)
	c.emitFloatRender(w)
	c.emitFloatToStr(w)
	c.emitPrintln(w)
	c.emitPrintFloat(w)
	c.emitPrintlnStr(w)
	c.emitPrintVal(w)
	c.emitStrHelpers(w)
	c.emitArrayHelpers(w)
	c.emitIOHelpers(w)
	c.emitRand(w)
	c.emitData(w)
	write(w, ".bss")
	if c.usesPrint || c.usesFloatRender() {
		write(w, "buffer:")
		write(w, fmt.Sprintf(".space %d", numericBufSize()), "buffer for number")
	}
	if c.usesPrint || c.usesPrintStr || c.usesArg || c.usesPanic || c.usesHeap() || c.usesReadline || c.usesReadFile || c.usesWriteFile {
		write(w, "written:")
		write(w, ".space 8", "Bytes written")
	}
	if c.usesArg {
		write(w, "argv_ptr:")
		write(w, ".space 8", "LPWSTR* argv")
		write(w, "argc_storage:")
		write(w, ".space 8", "int argc")
	}
	c.emitHeapBss(w)
	c.emitBssVars(w)
	return nil
}

func (c *Compiler) emitHeapBss(w io.Writer) {
	if c.usesReadline || c.usesReadFile {
		write(w, "__iobuf:")
		write(w, fmt.Sprintf(".space %d", ioBufSize), "I/O scratch buffer")
	}
	if c.usesReadFile || c.usesWriteFile {
		write(w, "__pathbuf:")
		write(w, fmt.Sprintf(".space %d", pathBufSize), "NUL-terminated path buffer")
	}
	if !c.usesHeap() {
		return
	}
	write(w, "__heap_cur:")
	write(w, ".space 8", "current chunk bump pointer (init 0)")
	write(w, "__heap_end:")
	write(w, ".space 8", "current chunk end pointer")
	write(w, "__heap_free:")
	write(w, ".space 8", "freelist head pointer")
	write(w, ".align 16")
	write(w, "__heap:")
	write(w, fmt.Sprintf(".space %d", heapSize), "initial bump heap chunk")
}

func (c *Compiler) emitWindowsArgvPreamble(w io.Writer) {
	if !c.usesArg {
		return
	}
	write(w, "  call GetCommandLineW", "RAX = LPWSTR")
	write(w, "  movq %rax, %rcx", "arg1: lpCmdLine")
	write(w, "  leaq argc_storage(%rip), %rdx", "arg2: pNumArgs")
	write(w, "  call CommandLineToArgvW", "RAX = LPWSTR*")
	write(w, "  movq %rax, argv_ptr(%rip)", "Save argv pointer")
}

// __str_to_float(rdi=ptr, rsi=len) -> xmm0=double.
// Panics on no-digit / trailing-byte inputs. No exponent support.
func (c *Compiler) emitStrToFloat(w io.Writer) {
	if !c.usesStrToFloat {
		return
	}
	write(w, "__str_to_float:")
	write(w, "  pxor %xmm0, %xmm0", "result = 0.0")
	write(w, "  movsd .Latof_one(%rip), %xmm2", "scale = 1.0")
	write(w, "  movsd .Latof_ten(%rip), %xmm3", "10.0")
	write(w, "  xorl %ecx, %ecx", "negative = 0")
	write(w, "  xorl %r8d, %r8d", "digit_consumed = 0")
	write(w, ".Latof_space:")
	write(w, "  testq %rsi, %rsi", "len == 0?")
	write(w, "  jz .Latof_finish", "Done")
	write(w, "  movzbq (%rdi), %rax", "Load byte")
	write(w, "  cmpb $0x20, %al", "' '")
	write(w, "  je .Latof_skip_ws", "Skip space")
	write(w, "  cmpb $0x09, %al", "'\\t'")
	write(w, "  je .Latof_skip_ws", "Skip tab")
	write(w, "  jmp .Latof_sign", "Done with whitespace")
	write(w, ".Latof_skip_ws:")
	write(w, "  incq %rdi", "Advance")
	write(w, "  decq %rsi", "len--")
	write(w, "  jmp .Latof_space", "Continue")
	write(w, ".Latof_sign:")
	write(w, "  cmpb $0x2D, (%rdi)", "'-'?")
	write(w, "  jne .Latof_plus", "Not '-'")
	write(w, "  movl $1, %ecx", "negative = 1")
	write(w, "  incq %rdi", "Skip '-'")
	write(w, "  decq %rsi", "len--")
	write(w, "  jmp .Latof_int", "Parse integer part")
	write(w, ".Latof_plus:")
	write(w, "  cmpb $0x2B, (%rdi)", "'+'?")
	write(w, "  jne .Latof_int", "Not '+'")
	write(w, "  incq %rdi", "Skip '+'")
	write(w, "  decq %rsi", "len--")
	write(w, ".Latof_int:")
	write(w, "  testq %rsi, %rsi", "len == 0?")
	write(w, "  jz .Latof_finish", "Done")
	write(w, "  movzbq (%rdi), %rax", "Load byte")
	write(w, "  cmpb $0x30, %al", "'0'")
	write(w, "  jb .Latof_dot", "Not a digit")
	write(w, "  cmpb $0x39, %al", "'9'")
	write(w, "  ja .Latof_dot", "Not a digit")
	write(w, "  movl $1, %r8d", "digit_consumed = 1")
	write(w, "  mulsd %xmm3, %xmm0", "result *= 10")
	write(w, "  subb $0x30, %al", "digit value")
	write(w, "  cvtsi2sd %rax, %xmm1", "digit -> double")
	write(w, "  addsd %xmm1, %xmm0", "result += digit")
	write(w, "  incq %rdi", "Advance")
	write(w, "  decq %rsi", "len--")
	write(w, "  jmp .Latof_int", "Continue")
	write(w, ".Latof_dot:")
	write(w, "  cmpb $0x2E, (%rdi)", "'.'?")
	write(w, "  jne .Latof_finish", "No fractional part")
	write(w, "  incq %rdi", "Skip '.'")
	write(w, "  decq %rsi", "len--")
	write(w, ".Latof_frac:")
	write(w, "  testq %rsi, %rsi", "len == 0?")
	write(w, "  jz .Latof_finish", "Done")
	write(w, "  movzbq (%rdi), %rax", "Load byte")
	write(w, "  cmpb $0x30, %al", "'0'")
	write(w, "  jb .Latof_finish", "Not a digit -> finish")
	write(w, "  cmpb $0x39, %al", "'9'")
	write(w, "  ja .Latof_finish", "Not a digit -> finish")
	write(w, "  movl $1, %r8d", "digit_consumed = 1")
	write(w, "  divsd %xmm3, %xmm2", "scale /= 10")
	write(w, "  subb $0x30, %al", "digit value")
	write(w, "  cvtsi2sd %rax, %xmm1", "digit -> double")
	write(w, "  mulsd %xmm2, %xmm1", "digit *= scale")
	write(w, "  addsd %xmm1, %xmm0", "result += digit*scale")
	write(w, "  incq %rdi", "Advance")
	write(w, "  decq %rsi", "len--")
	write(w, "  jmp .Latof_frac", "Continue")
	write(w, ".Latof_finish:")
	write(w, "  testl %r8d, %r8d", "any digit consumed?")
	write(w, "  jz __atof_invalid", "No digit -> panic")
	write(w, "  testq %rsi, %rsi", "trailing bytes left?")
	write(w, "  jnz __atof_invalid", "Garbage -> panic")
	write(w, "  testl %ecx, %ecx", "negative?")
	write(w, "  jz .Latof_ret", "Skip negation")
	write(w, "  movsd .Latof_neg_one(%rip), %xmm1", "-1.0")
	write(w, "  mulsd %xmm1, %xmm0", "Apply sign")
	write(w, ".Latof_ret:")
	write(w, "  ret", "Return")
	write(w, "")
	if c.goos() == "windows" {
		write(w, "__atof_invalid:")
		write(w, "  leaq .Lerr_float(%rip), %rcx", "Buffer")
		write(w, "  movq $20, %rdx", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
		return
	}
	write(w, "__atof_invalid:")
	write(w, "  leaq .Lerr_float(%rip), %rdi", "Buffer")
	write(w, "  movq $20, %rsi", "Length")
	write(w, "  jmp __panic", "Tail-call panic")
	write(w, "")
}

func (c *Compiler) emitStrToInt(w io.Writer) {
	if !c.usesStrToInt {
		return
	}
	write(w, "__str_to_int:")
	write(w, "  xorq %rax, %rax", "result = 0")
	write(w, "  xorq %rcx, %rcx", "sign flag = 0")
	write(w, "  testq %rsi, %rsi", "Empty?")
	write(w, "  jz __str_to_int_ret", "Done")
	write(w, "  movzbq (%rdi), %rdx", "Load first byte")
	write(w, "  cmpb $45, %dl", "'-'")
	write(w, "  jne __str_to_int_loop", "Not '-': skip")
	write(w, "  movq $1, %rcx", "negative")
	write(w, "  incq %rdi", "Skip '-'")
	write(w, "  decq %rsi", "len--")
	write(w, "__str_to_int_loop:")
	write(w, "  testq %rsi, %rsi", "End?")
	write(w, "  jz __str_to_int_done", "Done")
	write(w, "  movzbq (%rdi), %rdx", "Load byte")
	write(w, "  subq $48, %rdx", "'0'")
	write(w, "  imulq $10, %rax", "result *= 10")
	write(w, "  addq %rdx, %rax", "result += digit")
	write(w, "  incq %rdi", "Advance")
	write(w, "  decq %rsi", "len--")
	write(w, "  jmp __str_to_int_loop", "Continue")
	write(w, "__str_to_int_done:")
	write(w, "  testq %rcx, %rcx", "Negative?")
	write(w, "  jz __str_to_int_ret", "Skip negation")
	write(w, "  negq %rax", "Apply sign")
	write(w, "__str_to_int_ret:")
	write(w, "  ret", "Return")
	write(w, "")
}

// __alloc(rdi=size) -> rax=16B-aligned zeroed ptr. Checks freelist first,
// then bumps from the active chunk, expanding via OS mmap / VirtualAlloc when
// the current chunk is exhausted. Each block has a 16-byte header [-16:size, -8:next].
func (c *Compiler) emitAlloc(w io.Writer) {
	if !c.usesHeap() {
		return
	}
	write(w, "__alloc:")
	write(w, "  subq $56, %rsp", "32B shadow + 24B spills (16B aligned)")
	write(w, "  addq $15, %rdi", "round up to 16-byte boundary")
	write(w, "  andq $-16, %rdi")
	write(w, "  testq %rdi, %rdi")
	write(w, "  jnz .Lalloc_sz_ok")
	write(w, "  movq $16, %rdi", "minimum block size = 16")
	write(w, ".Lalloc_sz_ok:")
	write(w, "  movq %rdi, 32(%rsp)", "spill requested size")
	// 1. Search freelist for a block with size <= block.size <= size*2.
	write(w, "  leaq __heap_free(%rip), %r10", "prev = &__heap_free")
	write(w, "  movq (%r10), %r11", "cur = *prev")
	write(w, ".Lalloc_fl_loop:")
	write(w, "  testq %r11, %r11")
	write(w, "  jz .Lalloc_bump")
	write(w, "  movq 0(%r11), %rax", "block.size")
	write(w, "  cmpq %rdi, %rax")
	write(w, "  jb .Lalloc_fl_next")
	write(w, "  movq %rdi, %rcx")
	write(w, "  shlq $1, %rcx", "size * 2")
	write(w, "  cmpq %rcx, %rax")
	write(w, "  ja .Lalloc_fl_next")
	// Unlink and zero-fill reused block.
	write(w, "  movq 8(%r11), %rdx", "cur.next")
	write(w, "  movq %rdx, (%r10)", "*prev = cur.next")
	write(w, "  movq $0, 8(%r11)")
	write(w, "  leaq 16(%r11), %rdi", "dst = user ptr")
	write(w, "  movq %rax, %rcx", "bytes = block.size")
	write(w, "  xorl %eax, %eax")
	write(w, "  cld")
	write(w, "  rep stosb", "zero-init reused block")
	write(w, "  leaq 16(%r11), %rax")
	write(w, "  addq $56, %rsp")
	write(w, "  ret")
	write(w, ".Lalloc_fl_next:")
	write(w, "  leaq 8(%r11), %r10", "prev = &cur.next")
	write(w, "  movq 8(%r11), %r11", "cur = cur.next")
	write(w, "  jmp .Lalloc_fl_loop")
	// 2. Bump-allocate from current chunk, initializing BSS chunk lazily.
	write(w, ".Lalloc_bump:")
	write(w, "  movq __heap_cur(%rip), %r8")
	write(w, "  testq %r8, %r8")
	write(w, "  jnz .Lalloc_has_chunk")
	write(w, "  leaq __heap(%rip), %r8")
	write(w, "  movq %r8, __heap_cur(%rip)")
	write(w, fmt.Sprintf("  leaq %d(%%r8), %%r9", heapSize))
	write(w, "  movq %r9, __heap_end(%rip)")
	write(w, ".Lalloc_has_chunk:")
	write(w, "  movq 32(%rsp), %rcx", "size")
	write(w, "  addq $16, %rcx", "total = size + 16 header")
	write(w, "  leaq (%r8,%rcx,1), %r9", "newCur = cur + total")
	write(w, "  cmpq __heap_end(%rip), %r9")
	write(w, "  jbe .Lalloc_commit")
	// 3. Expand heap via OS chunk allocation (zeroed by OS).
	write(w, "  movq %rcx, %rax")
	write(w, "  addq $4095, %rax")
	write(w, "  andq $-4096, %rax", "page-align total")
	write(w, fmt.Sprintf("  movq $%d, %%rdx", heapGrowSize))
	write(w, "  cmpq %rdx, %rax")
	write(w, "  cmovbq %rdx, %rax", "chunk = max(4MiB, total)")
	write(w, "  movq %rax, 40(%rsp)", "spill chunkSize")
	if c.goos() == "windows" {
		write(w, "  xorq %rcx, %rcx", "lpAddress = NULL")
		write(w, "  movq %rax, %rdx", "dwSize = chunkSize")
		write(w, "  movq $0x3000, %r8", "MEM_COMMIT | MEM_RESERVE")
		write(w, "  movq $0x04, %r9", "PAGE_READWRITE")
		write(w, "  call VirtualAlloc")
		write(w, "  testq %rax, %rax")
		write(w, "  jz __oom")
	} else if c.goos() == "darwin" {
		write(w, "  movq %rax, %rsi", "length = chunkSize")
		write(w, "  xorq %rdi, %rdi", "addr = NULL")
		write(w, "  movq $3, %rdx", "PROT_READ | PROT_WRITE")
		write(w, "  movq $0x1002, %rcx", "MAP_PRIVATE | MAP_ANON (macOS)")
		write(w, "  movq $-1, %r8", "fd = -1")
		write(w, "  xorq %r9, %r9", "offset = 0")
		write(w, "  call _mmap")
		write(w, "  cmpq $-1, %rax", "MAP_FAILED?")
		write(w, "  je __oom")
	} else {
		write(w, "  movq %rax, %rsi", "length = chunkSize")
		write(w, "  xorq %rdi, %rdi", "addr = NULL")
		write(w, "  movq $3, %rdx", "PROT_READ | PROT_WRITE")
		write(w, "  movq $0x22, %r10", "MAP_PRIVATE | MAP_ANONYMOUS")
		write(w, "  movq $-1, %r8", "fd = -1")
		write(w, "  xorq %r9, %r9", "offset = 0")
		write(w, "  movq $9, %rax", "SYS_mmap")
		write(w, "  syscall")
		write(w, "  cmpq $-4095, %rax")
		write(w, "  jae __oom")
	}
	write(w, "  movq %rax, %r8", "cur = new chunk")
	write(w, "  movq 40(%rsp), %rcx", "chunkSize")
	write(w, "  leaq (%rax,%rcx,1), %rdx")
	write(w, "  movq %rdx, __heap_end(%rip)")
	write(w, "  movq 32(%rsp), %rcx", "size")
	write(w, "  addq $16, %rcx", "total")
	write(w, "  leaq (%r8,%rcx,1), %r9", "newCur")
	write(w, ".Lalloc_commit:")
	write(w, "  movq %r9, __heap_cur(%rip)")
	write(w, "  movq 32(%rsp), %rcx", "size")
	write(w, "  movq %rcx, 0(%r8)", "block.size = size")
	write(w, "  movq $0, 8(%r8)", "block.next = 0")
	write(w, "  leaq 16(%r8), %rax", "return user ptr")
	write(w, "  addq $56, %rsp")
	write(w, "  ret")
	write(w, "")
	// __free(rdi=user_ptr): push block onto freelist for reuse.
	write(w, "__free:")
	write(w, "  testq %rdi, %rdi")
	write(w, "  jz .Lfree_ret")
	write(w, "  subq $16, %rdi", "block header")
	write(w, "  movq __heap_free(%rip), %rax")
	write(w, "  movq %rax, 8(%rdi)", "block.next = head")
	write(w, "  movq %rdi, __heap_free(%rip)", "head = block")
	write(w, ".Lfree_ret:")
	write(w, "  ret")
	write(w, "")
}

// __int_to_str(rdi=value) -> rax=ptr to heap obj. Renders the int as ASCII
// into a stack buffer, then bump-allocates a [refcount,len,bytes] object and
// copies. Frame: 32B buffer + 24B spills = 56 (keeps RSP 16-aligned).
func (c *Compiler) emitIntToStr(w io.Writer) {
	if !c.usesIntToStr {
		return
	}
	write(w, "__int_to_str:")
	write(w, "  subq $56, %rsp", "32B buffer + 24B spills")
	write(w, "  movq %rdi, %r10", "Save original (for sign check)")
	write(w, "  movq %rdi, %rax", "value")
	write(w, "  testq %rax, %rax", "Check sign")
	write(w, "  jns .Lits_abs", "Non-negative: skip negation")
	write(w, "  negq %rax", "Absolute value")
	write(w, ".Lits_abs:")
	write(w, "  movq $10, %r8", "Base 10")
	write(w, "  leaq 31(%rsp), %r9", "Last byte of buffer")
	write(w, ".Lits_conv:")
	write(w, "  xorq %rdx, %rdx", "Clear RDX")
	write(w, "  divq %r8", "RAX / 10")
	write(w, "  addb $48, %dl", "Digit to ASCII")
	write(w, "  movb %dl, (%r9)", "Store digit")
	write(w, "  decq %r9", "Move back")
	write(w, "  testq %rax, %rax", "More digits?")
	write(w, "  jnz .Lits_conv", "Continue")
	write(w, "  testq %r10, %r10", "Original negative?")
	write(w, "  jns .Lits_pos", "Non-negative: skip sign")
	write(w, "  movb $45, (%r9)", "'-' sign")
	write(w, "  decq %r9", "Move back")
	write(w, ".Lits_pos:")
	write(w, "  incq %r9", "First char")
	write(w, "  leaq 32(%rsp), %rcx", "Past end of buffer")
	write(w, "  subq %r9, %rcx", "rcx = length")
	write(w, "  movq %r9, 32(%rsp)", "Spill chars ptr")
	write(w, "  movq %rcx, 40(%rsp)", "Spill length")
	write(w, "  movq %rcx, %rdi", "size = length")
	write(w, "  addq $16, %rdi", "+ header")
	write(w, "  call __alloc", "rax = heap obj ptr")
	write(w, "  movq %rax, 48(%rsp)", "Spill heap obj ptr")
	write(w, "  movq $0, (%rax)", "header.refcount = 0")
	write(w, "  movq 40(%rsp), %rcx", "length")
	write(w, "  movq %rcx, 8(%rax)", "header.len")
	write(w, "  movq 32(%rsp), %rsi", "src = chars ptr")
	write(w, "  leaq 16(%rax), %rdi", "dst = bytes start")
	write(w, "  cld", "DF = 0")
	write(w, "  rep movsb", "copy rcx bytes")
	write(w, "  movq 48(%rsp), %rax", "heap obj ptr")
	write(w, "  addq $56, %rsp", "Restore stack")
	write(w, "  ret", "Return")
	write(w, "")
}

// __arg_get(rdi=idx) -> rax=ptr to heap object [refcount, len, bytes].
// Linux: copies argv[idx] (UTF-8) into freshly bump-allocated heap object.
// Windows: WideCharToMultiByte the wide argv[idx] into bump-allocated object.
func (c *Compiler) emitArgGet(w io.Writer) {
	if !c.usesArg {
		return
	}
	if c.goos() == "windows" {
		c.emitArgGetWindows(w)
		return
	}
	write(w, "__arg_get:")
	write(w, "  cmpq $1, %rdi", "idx >= 1?")
	write(w, "  jl __arg_oob", "out of range")
	if c.goos() == "darwin" {
		write(w, "  movq argc_storage(%rip), %rax", "argc")
		write(w, "  cmpq %rax, %rdi", "idx < argc?")
		write(w, "  jge __arg_oob", "out of range")
		write(w, "  movq argv_ptr(%rip), %r11", "argv base")
		write(w, "  movq (%r11,%rdi,8), %rsi", "argv[N] (UTF-8 ptr)")
	} else {
		write(w, "  movq argv_base(%rip), %r11", "argv base")
		write(w, "  movq (%r11), %rax", "argc")
		write(w, "  cmpq %rax, %rdi", "idx < argc?")
		write(w, "  jge __arg_oob", "out of range")
		write(w, "  incq %rdi", "N+1 (skip argc slot in argv frame)")
		write(w, "  movq (%r11,%rdi,8), %rsi", "argv[N] (UTF-8 ptr)")
	}
	write(w, "  movq %rsi, %rcx", "Walk from start")
	write(w, "__arg_get_len:")
	write(w, "  cmpb $0, (%rcx)", "Null byte?")
	write(w, "  je __arg_get_len_done", "Done")
	write(w, "  incq %rcx", "Next byte")
	write(w, "  jmp __arg_get_len", "Loop")
	write(w, "__arg_get_len_done:")
	write(w, "  subq %rsi, %rcx", "rcx = len")
	write(w, "  pushq %rsi", "save src ptr")
	write(w, "  pushq %rcx", "save len")
	write(w, "  movq %rcx, %rdi", "size = len")
	write(w, "  addq $16, %rdi", "+ header (refcount + len)")
	write(w, "  call __alloc", "rax = heap obj ptr")
	write(w, "  popq %rcx", "len")
	write(w, "  popq %rsi", "src ptr")
	write(w, "  movq $0, (%rax)", "header.refcount = 0")
	write(w, "  movq %rcx, 8(%rax)", "header.len")
	write(w, "  leaq 16(%rax), %rdi", "dst = bytes start")
	write(w, "  pushq %rax", "save heap obj ptr")
	write(w, "  cld", "DF = 0 for forward copy")
	write(w, "  rep movsb", "copy rcx bytes from rsi to rdi")
	write(w, "  popq %rax", "restore heap obj ptr")
	write(w, "  ret", "Return")
	write(w, "")
}

func (c *Compiler) emitArgGetWindows(w io.Writer) {
	// Frame: shadow(32) + 4 stack args(32) + 3 spills(24) = 88 bytes (16-aligned).
	write(w, "__arg_get:")
	write(w, "  cmpq $1, %rdi", "idx >= 1?")
	write(w, "  jl __arg_oob", "out of range")
	write(w, "  movq argc_storage(%rip), %rax", "argc")
	write(w, "  cmpq %rax, %rdi", "idx < argc?")
	write(w, "  jge __arg_oob", "out of range")
	write(w, "  subq $88, %rsp", "frame")
	write(w, "  movq argv_ptr(%rip), %rax", "argv base")
	write(w, "  movq (%rax,%rdi,8), %r10", "wide ptr argv[idx]")
	write(w, "  movq %r10, 64(%rsp)", "spill wide ptr")
	// 1st WideCharToMultiByte: query byte size (incl null terminator).
	write(w, "  movq $65001, %rcx", "CP_UTF8")
	write(w, "  xorq %rdx, %rdx", "dwFlags")
	write(w, "  movq %r10, %r8", "lpWideCharStr")
	write(w, "  movq $-1, %r9", "cchWideChar = -1 (null-term)")
	write(w, "  movq $0, 32(%rsp)", "lpMultiByteStr = NULL")
	write(w, "  movq $0, 40(%rsp)", "cbMultiByte = 0 (query)")
	write(w, "  movq $0, 48(%rsp)", "lpDefaultChar = NULL")
	write(w, "  movq $0, 56(%rsp)", "lpUsedDefaultChar = NULL")
	write(w, "  call WideCharToMultiByte", "RAX = byte count incl null")
	write(w, "  movq %rax, 72(%rsp)", "spill byte count")
	// __alloc(size = 16 (header) + (byteCount - 1) (bytes excl null))
	//                = 15 + byteCount
	write(w, "  leaq 15(%rax), %rdi", "alloc size = 16 + byteCount - 1")
	write(w, "  call __alloc", "rax = heap obj ptr")
	write(w, "  movq %rax, 80(%rsp)", "spill heap obj ptr")
	write(w, "  movq $0, (%rax)", "header.refcount = 0")
	write(w, "  movq 72(%rsp), %rdx", "byte count")
	write(w, "  decq %rdx", "len = byteCount - 1")
	write(w, "  movq %rdx, 8(%rax)", "header.len")
	// 2nd WideCharToMultiByte: convert into heap+16
	write(w, "  movq $65001, %rcx", "CP_UTF8")
	write(w, "  xorq %rdx, %rdx", "dwFlags")
	write(w, "  movq 64(%rsp), %r8", "lpWideCharStr")
	write(w, "  movq $-1, %r9", "cchWideChar = -1")
	write(w, "  movq 80(%rsp), %r10", "heap obj ptr")
	write(w, "  addq $16, %r10", "bytes start")
	write(w, "  movq %r10, 32(%rsp)", "lpMultiByteStr")
	write(w, "  movq 72(%rsp), %r10", "byte count")
	write(w, "  movq %r10, 40(%rsp)", "cbMultiByte")
	write(w, "  movq $0, 48(%rsp)", "lpDefaultChar = NULL")
	write(w, "  movq $0, 56(%rsp)", "lpUsedDefaultChar = NULL")
	write(w, "  call WideCharToMultiByte", "Convert into buf")
	write(w, "  movq 80(%rsp), %rax", "heap obj ptr")
	write(w, "  addq $88, %rsp", "Restore stack")
	write(w, "  ret", "Return")
	write(w, "")
}

// __arg_oob writes "arg out of range\n" to stderr and exits 1.
func (c *Compiler) emitArgOob(w io.Writer) {
	if !c.usesArg {
		return
	}
	if c.goos() == "windows" {
		write(w, "__arg_oob:")
		write(w, "  subq $40, %rsp", "shadow + 5th arg (no return path)")
		write(w, "  movq $-12, %rcx", "STD_ERROR_HANDLE")
		write(w, "  call GetStdHandle", "RAX = stderr")
		write(w, "  movq %rax, %rcx", "Handle")
		write(w, "  leaq .Lerr_oob(%rip), %rdx", "Buffer")
		write(w, "  movq $17, %r8", "Length")
		write(w, "  leaq written(%rip), %r9", "Bytes written")
		write(w, "  movq $0, 32(%rsp)", "lpOverlapped = NULL")
		write(w, "  call WriteFile", "Write to stderr")
		write(w, "  movq $1, %rcx", "Exit code 1")
		write(w, "  call ExitProcess", "Exit (no return)")
		write(w, "")
		return
	}
	if c.goos() == "darwin" {
		write(w, "__arg_oob:")
		write(w, "  subq $8, %rsp", "align stack")
		write(w, "  movq $2, %rdi", "stderr")
		write(w, "  leaq .Lerr_oob(%rip), %rsi", "Buffer")
		write(w, "  movq $17, %rdx", "Length")
		write(w, "  call _write")
		write(w, "  movq $1, %rdi", "Status 1")
		write(w, "  call _exit")
		write(w, "")
		return
	}
	write(w, "__arg_oob:")
	write(w, "  movq $1, %rax", "Syscall: write")
	write(w, "  movq $2, %rdi", "stderr")
	write(w, "  leaq .Lerr_oob(%rip), %rsi", "Buffer")
	write(w, "  movq $17, %rdx", "Length")
	write(w, "  syscall", "Call kernel")
	write(w, "  movq $60, %rax", "Syscall: exit")
	write(w, "  movq $1, %rdi", "Status 1")
	write(w, "  syscall", "Call kernel (no return)")
	write(w, "")
}

// __panic(bytes_ptr, len) writes the message to stderr and exits 1. Never
// returns. Linux args: rdi=ptr, rsi=len. Windows args: rcx=ptr, rdx=len.
// __div_zero is a small trampoline used by div/mod runtime checks.
func (c *Compiler) emitPanic(w io.Writer) {
	if !c.usesPanic && !c.usesHeap() {
		return
	}
	if c.goos() == "windows" {
		write(w, "__panic:")
		write(w, "  subq $56, %rsp", "Shadow + 5th arg + spill")
		write(w, "  movq %rcx, 40(%rsp)", "Spill bytes ptr")
		write(w, "  movq %rdx, 48(%rsp)", "Spill len")
		write(w, "  movq $-12, %rcx", "STD_ERROR_HANDLE")
		write(w, "  call GetStdHandle", "RAX = stderr")
		write(w, "  movq %rax, %r12", "Save handle (callee-saved)")
		write(w, "  movq %r12, %rcx", "Handle")
		write(w, "  movq 40(%rsp), %rdx", "Buffer ptr")
		write(w, "  movq 48(%rsp), %r8", "Length")
		write(w, "  leaq written(%rip), %r9", "Bytes written")
		write(w, "  movq $0, 32(%rsp)", "lpOverlapped = NULL")
		write(w, "  call WriteFile", "Write message")
		write(w, "  movq %r12, %rcx", "Handle")
		write(w, "  leaq .Lnl(%rip), %rdx", "Newline ptr")
		write(w, "  movq $1, %r8", "Length 1")
		write(w, "  leaq written(%rip), %r9", "Bytes written")
		write(w, "  movq $0, 32(%rsp)", "lpOverlapped = NULL")
		write(w, "  call WriteFile", "Write trailing newline")
		write(w, "  movq $1, %rcx", "Exit code 1")
		write(w, "  call ExitProcess", "Exit (no return)")
		write(w, "")
		write(w, "__div_zero:")
		write(w, "  leaq .Lerr_div(%rip), %rcx", "Buffer")
		write(w, "  movq $16, %rdx", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
		if c.usesOpTypeErr {
			write(w, "__op_type_err:")
			write(w, "  leaq .Lerr_optype(%rip), %rcx", "Buffer")
			write(w, "  movq $21, %rdx", "Length")
			write(w, "  jmp __panic", "Tail-call panic")
			write(w, "")
		}
		if c.usesNegShift {
			write(w, "__neg_shift:")
			write(w, "  leaq .Lerr_negshift(%rip), %rcx", "Buffer")
			write(w, "  movq $21, %rdx", "Length")
			write(w, "  jmp __panic", "Tail-call panic")
			write(w, "")
		}
		if c.usesSqrtNeg {
			write(w, "__sqrt_neg:")
			write(w, "  leaq .Lerr_sqrt(%rip), %rcx", "Buffer")
			write(w, "  movq $23, %rdx", "Length")
			write(w, "  jmp __panic", "Tail-call panic")
			write(w, "")
		}
		if c.usesIdxOob {
			write(w, "__idx_oob:")
			write(w, "  leaq .Lerr_idx(%rip), %rcx", "Buffer")
			write(w, "  movq $18, %rdx", "Length")
			write(w, "  jmp __panic", "Tail-call panic")
			write(w, "")
		}
		if c.usesIOErr {
			write(w, "__io_err:")
			write(w, "  leaq .Lerr_io(%rip), %rcx", "Buffer")
			write(w, "  movq $8, %rdx", "Length")
			write(w, "  jmp __panic", "Tail-call panic")
			write(w, "")
		}
		if c.usesHeap() {
			write(w, "__oom:")
			write(w, "  leaq .Lerr_oom(%rip), %rcx", "Buffer")
			write(w, "  movq $13, %rdx", "Length")
			write(w, "  jmp __panic", "Tail-call panic")
			write(w, "")
		}
		return
	}
	if c.goos() == "darwin" {
		write(w, "__panic:")
		write(w, "  subq $24, %rsp", "spills + 16B align")
		write(w, "  movq %rdi, 0(%rsp)")
		write(w, "  movq %rsi, 8(%rsp)")
		write(w, "  movq $2, %rdi", "stderr")
		write(w, "  movq 0(%rsp), %rsi")
		write(w, "  movq 8(%rsp), %rdx")
		write(w, "  call _write")
		write(w, "  movq $2, %rdi", "stderr")
		write(w, "  leaq .Lnl(%rip), %rsi")
		write(w, "  movq $1, %rdx")
		write(w, "  call _write")
		write(w, "  movq $1, %rdi", "Status 1")
		write(w, "  call _exit")
		write(w, "")
	} else {
		write(w, "__panic:")
		write(w, "  movq %rsi, %rdx", "Length to RDX (syscall arg 3)")
		write(w, "  movq %rdi, %rsi", "Buffer to RSI (syscall arg 2)")
		write(w, "  movq $2, %rdi", "stderr")
		write(w, "  movq $1, %rax", "Syscall: write")
		write(w, "  syscall", "Call kernel")
		write(w, "  movq $1, %rax", "Syscall: write")
		write(w, "  movq $2, %rdi", "stderr")
		write(w, "  leaq .Lnl(%rip), %rsi", "Newline ptr")
		write(w, "  movq $1, %rdx", "Length 1")
		write(w, "  syscall", "Write trailing newline")
		write(w, "  movq $60, %rax", "Syscall: exit")
		write(w, "  movq $1, %rdi", "Status 1")
		write(w, "  syscall", "Call kernel (no return)")
		write(w, "")
	}
	write(w, "__div_zero:")
	write(w, "  leaq .Lerr_div(%rip), %rdi", "Buffer")
	write(w, "  movq $16, %rsi", "Length")
	write(w, "  jmp __panic", "Tail-call panic")
	write(w, "")
	if c.usesOpTypeErr {
		write(w, "__op_type_err:")
		write(w, "  leaq .Lerr_optype(%rip), %rdi", "Buffer")
		write(w, "  movq $21, %rsi", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
	}
	if c.usesNegShift {
		write(w, "__neg_shift:")
		write(w, "  leaq .Lerr_negshift(%rip), %rdi", "Buffer")
		write(w, "  movq $21, %rsi", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
	}
	if c.usesSqrtNeg {
		write(w, "__sqrt_neg:")
		write(w, "  leaq .Lerr_sqrt(%rip), %rdi", "Buffer")
		write(w, "  movq $23, %rsi", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
	}
	if c.usesIdxOob {
		write(w, "__idx_oob:")
		write(w, "  leaq .Lerr_idx(%rip), %rdi", "Buffer")
		write(w, "  movq $18, %rsi", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
	}
	if c.usesIOErr {
		write(w, "__io_err:")
		write(w, "  leaq .Lerr_io(%rip), %rdi", "Buffer")
		write(w, "  movq $8, %rsi", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
	}
	if c.usesHeap() {
		write(w, "__oom:")
		write(w, "  leaq .Lerr_oom(%rip), %rdi", "Buffer")
		write(w, "  movq $13, %rsi", "Length")
		write(w, "  jmp __panic", "Tail-call panic")
		write(w, "")
	}
}

func (c *Compiler) emitPrintln(w io.Writer) {
	if !c.usesPrint {
		return
	}
	if c.goos() == "windows" {
		c.emitPrintlnWindows(w)
		return
	}
	write(w, "__print_int:")
	write(w, "  movq %rdi, %r10", "Save input value (preserved across syscall)")
	write(w, "  movq %rdi, %rax", "Value for division")
	write(w, "  testq %rax, %rax", "Check sign")
	write(w, "  jns .Lpi_abs", "Non-negative: skip negation")
	write(w, "  negq %rax", "Absolute value for unsigned div")
	write(w, ".Lpi_abs:")
	write(w, "  movq $10, %r8", "Base 10")
	write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%r9", numericBufSize()-1), "Last byte of buffer")
	write(w, ".Lpi_conv:")
	write(w, "  xorq %rdx, %rdx", "Clear RDX for division")
	write(w, "  divq %r8", "RAX / 10")
	write(w, "  addb $48, %dl", "Digit to ASCII")
	write(w, "  movb %dl, (%r9)", "Store digit")
	write(w, "  decq %r9", "Move back")
	write(w, "  testq %rax, %rax", "More digits?")
	write(w, "  jnz .Lpi_conv", "Continue")
	write(w, "  testq %r10, %r10", "Original negative?")
	write(w, "  jns .Lpi_pos", "Non-negative: skip sign")
	write(w, "  movb $45, (%r9)", "'-' sign")
	write(w, "  decq %r9", "Move back")
	write(w, ".Lpi_pos:")
	write(w, "  incq %r9", "First char")
	if c.goos() == "darwin" {
		write(w, "  subq $24, %rsp", "spill r10 + 16B align")
		write(w, "  movq %r10, 0(%rsp)")
		write(w, "  movq $1, %rdi", "Stdout")
		write(w, "  movq %r9, %rsi", "Buffer")
		write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%rdx", numericBufSize()), "Past end of buffer")
		write(w, "  subq %r9, %rdx", "Length")
		write(w, "  call _write")
		write(w, "  movq 0(%rsp), %rax", "Return original value")
		write(w, "  addq $24, %rsp")
		write(w, "  ret", "Return")
	} else {
		write(w, "  movq $1, %rax", "Syscall: write")
		write(w, "  movq $1, %rdi", "Stdout")
		write(w, "  movq %r9, %rsi", "Buffer")
		write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%rdx", numericBufSize()), "Past end of buffer")
		write(w, "  subq %r9, %rdx", "Length")
		write(w, "  syscall", "Call kernel")
		write(w, "  movq %r10, %rax", "Return original value")
		write(w, "  ret", "Return")
	}
	write(w, "")
}

func (c *Compiler) emitPrintlnWindows(w io.Writer) {
	write(w, "__print_int:")
	write(w, "  subq $56, %rsp", "Shadow + 5th arg + spill, keep RSP aligned")
	write(w, "  movq %rcx, 40(%rsp)", "Spill input value")
	write(w, "  movq %rcx, %rax", "Value for division")
	write(w, "  testq %rax, %rax", "Check sign")
	write(w, "  jns .Lpi_abs", "Non-negative: skip negation")
	write(w, "  negq %rax", "Absolute value for unsigned div")
	write(w, ".Lpi_abs:")
	write(w, "  movq $10, %r8", "Base 10")
	write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%r9", numericBufSize()-1), "Last byte of buffer")
	write(w, ".Lpi_conv:")
	write(w, "  xorq %rdx, %rdx", "Clear RDX for division")
	write(w, "  divq %r8", "RAX / 10")
	write(w, "  addb $48, %dl", "Digit to ASCII")
	write(w, "  movb %dl, (%r9)", "Store digit")
	write(w, "  decq %r9", "Move back")
	write(w, "  testq %rax, %rax", "More digits?")
	write(w, "  jnz .Lpi_conv", "Continue")
	write(w, "  movq 40(%rsp), %rax", "Reload original")
	write(w, "  testq %rax, %rax", "Original negative?")
	write(w, "  jns .Lpi_pos", "Non-negative: skip sign")
	write(w, "  movb $45, (%r9)", "'-' sign")
	write(w, "  decq %r9", "Move back")
	write(w, ".Lpi_pos:")
	write(w, "  incq %r9", "First char")
	write(w, "  movq %r9, 48(%rsp)", "Spill buffer ptr across GetStdHandle")
	write(w, "  movq $-11, %rcx", "STD_OUTPUT_HANDLE")
	write(w, "  call GetStdHandle", "Get stdout handle")
	write(w, "  movq %rax, %rcx", "Handle")
	write(w, "  movq 48(%rsp), %rdx", "Buffer ptr")
	write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%r8", numericBufSize()), "Past end of buffer")
	write(w, "  subq %rdx, %r8", "Length")
	write(w, "  leaq written(%rip), %r9", "Bytes written")
	write(w, "  movq $0, 32(%rsp)", "lpOverlapped = NULL")
	write(w, "  call WriteFile", "Write to stdout")
	write(w, "  movq 40(%rsp), %rax", "Return original value")
	write(w, "  addq $56, %rsp", "Restore stack")
	write(w, "  ret", "Return")
	write(w, "")
}

// __float_render(xmm0=double) -> rax=start, rdx=length. Writes the formatted
// number into `buffer` (right-to-left) using floatPrintDigits fractional
// digits, then trims trailing zeros (keeping at least one digit after '.').
func (c *Compiler) emitFloatRender(w io.Writer) {
	if !c.usesFloatRender() {
		return
	}
	write(w, "__float_render:")
	write(w, "  movq %xmm0, %rax")
	write(w, "  testq %rax, %rax", "Sign bit?")
	write(w, "  jns .Lpf_pos")
	write(w, "  movl $1, %r11d")
	write(w, "  movsd .Lpf_neg_one(%rip), %xmm1")
	write(w, "  mulsd %xmm1, %xmm0")
	write(w, "  jmp .Lpf_abs_done")
	write(w, ".Lpf_pos:")
	write(w, "  xorl %r11d, %r11d")
	write(w, ".Lpf_abs_done:")
	scale := floatPrintScale()
	write(w, "  cvttsd2si %xmm0, %r10", "Integer part (truncate)")
	write(w, "  cvtsi2sd %r10, %xmm1")
	write(w, "  subsd %xmm1, %xmm0", "xmm0 = fractional")
	write(w, "  movsd .Lpf_scale(%rip), %xmm1")
	write(w, "  mulsd %xmm1, %xmm0")
	write(w, "  cvtsd2si %xmm0, %rcx", fmt.Sprintf("round-to-nearest-even (matches %%.%df)", floatPrintDigits))
	// 10^17 doesn't fit a 32-bit signed immediate, so load via movabsq.
	write(w, fmt.Sprintf("  movabsq $%d, %%r9", scale), "10^N scale")
	write(w, "  cmpq %r9, %rcx")
	write(w, "  jl .Lpf_no_carry")
	write(w, "  subq %r9, %rcx", "Carry (e.g. 4.9999...->5.000...)")
	write(w, "  incq %r10")
	write(w, ".Lpf_no_carry:")
	write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%r9", numericBufSize()-1), "Write right-to-left from last byte")
	write(w, "  movq $10, %rdi")
	write(w, "  movq %rcx, %rax")
	write(w, fmt.Sprintf("  movq $%d, %%r8", floatPrintDigits), fmt.Sprintf("%d fractional digits", floatPrintDigits))
	write(w, ".Lpf_frac:")
	write(w, "  xorq %rdx, %rdx")
	write(w, "  divq %rdi")
	write(w, "  addb $48, %dl")
	write(w, "  movb %dl, (%r9)")
	write(w, "  decq %r9")
	write(w, "  decq %r8")
	write(w, "  jnz .Lpf_frac")
	write(w, "  movb $46, (%r9)", "'.'")
	write(w, "  decq %r9")
	write(w, "  movq %r10, %rax")
	write(w, "  testq %rax, %rax")
	write(w, "  jnz .Lpf_int")
	write(w, "  movb $48, (%r9)", "Lone '0' for integer 0")
	write(w, "  decq %r9")
	write(w, "  jmp .Lpf_int_done")
	write(w, ".Lpf_int:")
	write(w, "  xorq %rdx, %rdx")
	write(w, "  divq %rdi")
	write(w, "  addb $48, %dl")
	write(w, "  movb %dl, (%r9)")
	write(w, "  decq %r9")
	write(w, "  testq %rax, %rax")
	write(w, "  jnz .Lpf_int")
	write(w, ".Lpf_int_done:")
	write(w, "  testl %r11d, %r11d")
	write(w, "  jz .Lpf_no_sign")
	write(w, "  movb $45, (%r9)", "'-'")
	write(w, "  decq %r9")
	write(w, ".Lpf_no_sign:")
	write(w, "  incq %r9", "First char")
	// Trim trailing fractional zeros, keeping at least one digit after '.'.
	// Fractional region spans [buffer+firstFrac, buffer+lastByte]; '.' sits
	// at buffer+firstFrac-1.
	firstFrac := numericBufSize() - floatPrintDigits
	lastByte := numericBufSize() - 1
	write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%r10", lastByte), "End (last fractional digit)")
	write(w, fmt.Sprintf("  leaq buffer+%d(%%rip), %%rdi", firstFrac), "Min end (keep one frac digit)")
	write(w, ".Lpf_trim:")
	write(w, "  cmpq %rdi, %r10")
	write(w, "  jbe .Lpf_trim_done", "At min: stop")
	write(w, "  cmpb $48, (%r10)", "Zero?")
	write(w, "  jne .Lpf_trim_done")
	write(w, "  decq %r10")
	write(w, "  jmp .Lpf_trim")
	write(w, ".Lpf_trim_done:")
	write(w, "  incq %r10", "Past-end after trim")
	write(w, "  movq %r9, %rax", "Output: start ptr")
	write(w, "  movq %r10, %rdx")
	write(w, "  subq %r9, %rdx", "Output: length")
	write(w, "  ret")
	write(w, "")
}

// __print_float(xmm0=double): renders via __float_render, then __print_str.
func (c *Compiler) emitPrintFloat(w io.Writer) {
	if !c.usesPrintFloat {
		return
	}
	write(w, "__print_float:")
	if c.goos() == "windows" {
		write(w, "  subq $56, %rsp")
		write(w, "  call __float_render")
		write(w, "  movq %rax, %rcx")
		write(w, "  call __print_str")
		write(w, "  addq $56, %rsp")
	} else {
		write(w, "  subq $8, %rsp")
		write(w, "  call __float_render")
		write(w, "  movq %rax, %rdi")
		write(w, "  movq %rdx, %rsi")
		write(w, "  call __print_str")
		write(w, "  addq $8, %rsp")
	}
	write(w, "  ret")
	write(w, "")
}

// __float_to_str(xmm0=double) -> rax=heap obj ptr. Renders via __float_render
// then bump-allocates [refcount,len,bytes] and copies.
func (c *Compiler) emitFloatToStr(w io.Writer) {
	if !c.usesFloatToStr {
		return
	}
	write(w, "__float_to_str:")
	if c.goos() == "windows" {
		write(w, "  subq $56, %rsp", "32 shadow + 24 spill")
		write(w, "  call __float_render")
		write(w, "  movq %rax, 32(%rsp)", "spill start")
		write(w, "  movq %rdx, 40(%rsp)", "spill length")
		write(w, "  movq %rdx, %rdi")
		write(w, "  addq $16, %rdi", "alloc size")
		write(w, "  call __alloc")
		write(w, "  movq %rax, 48(%rsp)", "spill heap ptr")
		write(w, "  movq $0, (%rax)", "refcount")
		write(w, "  movq 40(%rsp), %rcx")
		write(w, "  movq %rcx, 8(%rax)", "len")
		write(w, "  movq 32(%rsp), %rsi")
		write(w, "  leaq 16(%rax), %rdi")
		write(w, "  cld")
		write(w, "  rep movsb")
		write(w, "  movq 48(%rsp), %rax")
		write(w, "  addq $56, %rsp")
	} else {
		write(w, "  subq $24, %rsp", "spills for start, length, heap ptr")
		write(w, "  call __float_render")
		write(w, "  movq %rax, 0(%rsp)")
		write(w, "  movq %rdx, 8(%rsp)")
		write(w, "  movq %rdx, %rdi")
		write(w, "  addq $16, %rdi", "alloc size")
		write(w, "  call __alloc")
		write(w, "  movq %rax, 16(%rsp)")
		write(w, "  movq $0, (%rax)", "refcount")
		write(w, "  movq 8(%rsp), %rcx")
		write(w, "  movq %rcx, 8(%rax)", "len")
		write(w, "  movq 0(%rsp), %rsi")
		write(w, "  leaq 16(%rax), %rdi")
		write(w, "  cld")
		write(w, "  rep movsb")
		write(w, "  movq 16(%rsp), %rax")
		write(w, "  addq $24, %rsp")
	}
	write(w, "  ret")
	write(w, "")
}

func (c *Compiler) emitPrintlnStr(w io.Writer) {
	if !c.usesPrintStr {
		return
	}
	if c.goos() == "windows" {
		c.emitPrintlnStrWindows(w)
		return
	}
	if c.goos() == "darwin" {
		write(w, "__print_str:")
		write(w, "  subq $8, %rsp", "align stack")
		write(w, "  movq %rsi, %rdx", "Length")
		write(w, "  movq %rdi, %rsi", "Buffer")
		write(w, "  movq $1, %rdi", "Stdout")
		write(w, "  call _write")
		write(w, "  addq $8, %rsp")
		write(w, "  ret")
		write(w, "")
		return
	}
	write(w, "__print_str:")
	write(w, "  movq %rsi, %rdx", "Length to RDX (syscall arg 3)")
	write(w, "  movq %rdi, %rsi", "Buffer to RSI (syscall arg 2)")
	write(w, "  movq $1, %rdi", "Stdout")
	write(w, "  movq $1, %rax", "Syscall: write")
	write(w, "  syscall", "Call kernel")
	write(w, "  ret", "Return")
	write(w, "")
}

func (c *Compiler) emitPrintlnStrWindows(w io.Writer) {
	write(w, "__print_str:")
	write(w, "  subq $56, %rsp", "Shadow + 5th arg + spill")
	write(w, "  movq %rcx, 40(%rsp)", "Spill string ptr")
	write(w, "  movq %rdx, 48(%rsp)", "Spill length")
	write(w, "  movq $-11, %rcx", "STD_OUTPUT_HANDLE")
	write(w, "  call GetStdHandle", "Get stdout handle")
	write(w, "  movq %rax, %rcx", "Handle")
	write(w, "  movq 40(%rsp), %rdx", "Buffer ptr")
	write(w, "  movq 48(%rsp), %r8", "Length")
	write(w, "  leaq written(%rip), %r9", "Bytes written")
	write(w, "  movq $0, 32(%rsp)", "lpOverlapped = NULL")
	write(w, "  call WriteFile", "Write to stdout")
	write(w, "  addq $56, %rsp", "Restore stack")
	write(w, "  ret", "Return")
	write(w, "")
}

// __print_val(rdi=tag, rsi=payload) -> rax (value for INT, 0 otherwise).
func (c *Compiler) emitPrintVal(w io.Writer) {
	if !c.usesPrint {
		return
	}
	write(w, "__print_val:")
	write(w, "  subq $40, %rsp", "spills for array iteration + 16B align")
	write(w, "  testq %rdi, %rdi", "INT?")
	write(w, "  jz .Lpv_int")
	write(w, "  cmpq $2, %rdi", "FLOAT?")
	write(w, "  je .Lpv_float")
	write(w, "  cmpq $3, %rdi", "ARRAY?")
	write(w, "  je .Lpv_array")
	// STR: rsi = heap obj ptr
	if c.goos() == "windows" {
		write(w, "  movq 8(%rsi), %rdx")
		write(w, "  leaq 16(%rsi), %rcx")
	} else {
		write(w, "  movq 8(%rsi), %rdx")
		write(w, "  leaq 16(%rsi), %rdi")
		write(w, "  movq %rdx, %rsi")
	}
	write(w, "  call __print_str")
	write(w, "  xorq %rax, %rax")
	write(w, "  addq $40, %rsp")
	write(w, "  ret")
	write(w, ".Lpv_int:")
	if c.goos() == "windows" {
		write(w, "  movq %rsi, %rcx")
	} else {
		write(w, "  movq %rsi, %rdi")
	}
	write(w, "  call __print_int")
	write(w, "  addq $40, %rsp")
	write(w, "  ret")
	write(w, ".Lpv_float:")
	write(w, "  movq %rsi, %xmm0")
	write(w, "  call __print_float")
	write(w, "  xorq %rax, %rax")
	write(w, "  addq $40, %rsp")
	write(w, "  ret")
	write(w, ".Lpv_array:")
	write(w, "  movq %rsi, 0(%rsp)", "arr obj")
	write(w, "  movq $0, 8(%rsp)", "i = 0")
	if c.goos() == "windows" {
		write(w, "  leaq .Llbrack(%rip), %rcx")
		write(w, "  movq $1, %rdx")
	} else {
		write(w, "  leaq .Llbrack(%rip), %rdi")
		write(w, "  movq $1, %rsi")
	}
	write(w, "  call __print_str")
	write(w, ".Lpv_arr_loop:")
	write(w, "  movq 0(%rsp), %r10", "arr obj")
	write(w, "  movq 8(%rsp), %r11", "i")
	write(w, "  cmpq 8(%r10), %r11", "i >= len?")
	write(w, "  jae .Lpv_arr_end")
	write(w, "  testq %r11, %r11")
	write(w, "  jz .Lpv_arr_elem")
	if c.goos() == "windows" {
		write(w, "  leaq .Lcomma_sp(%rip), %rcx")
		write(w, "  movq $2, %rdx")
	} else {
		write(w, "  leaq .Lcomma_sp(%rip), %rdi")
		write(w, "  movq $2, %rsi")
	}
	write(w, "  call __print_str")
	write(w, ".Lpv_arr_elem:")
	write(w, "  movq 0(%rsp), %r10")
	write(w, "  movq 8(%rsp), %r11")
	write(w, "  movq 24(%r10), %rax", "data ptr")
	write(w, "  shlq $4, %r11")
	write(w, "  movq (%rax,%r11), %rdi", "elem tag")
	write(w, "  movq 8(%rax,%r11), %rsi", "elem payload")
	write(w, "  call __print_val")
	write(w, "  incq 8(%rsp)")
	write(w, "  jmp .Lpv_arr_loop")
	write(w, ".Lpv_arr_end:")
	if c.goos() == "windows" {
		write(w, "  leaq .Lrbrack(%rip), %rcx")
		write(w, "  movq $1, %rdx")
	} else {
		write(w, "  leaq .Lrbrack(%rip), %rdi")
		write(w, "  movq $1, %rsi")
	}
	write(w, "  call __print_str")
	write(w, "  xorq %rax, %rax")
	write(w, "  addq $40, %rsp")
	write(w, "  ret")
	write(w, "")
}

// emitArrayHelpers emits __arr_new, __arr_push, __arr_pop.
// Array header (32B): +0 refcount, +8 len, +16 cap, +24 data_ptr.
func (c *Compiler) emitArrayHelpers(w io.Writer) {
	if !c.usesArray {
		return
	}
	// __arr_new(rdi=len) -> rax=arrObj
	write(w, "__arr_new:")
	write(w, "  subq $24, %rsp", "0:len 8:cap 16:hdr")
	write(w, "  testq %rdi, %rdi")
	write(w, "  js __idx_oob")
	write(w, "  movq %rdi, 0(%rsp)", "len")
	write(w, "  movq $4, %rax")
	write(w, "  cmpq %rax, %rdi")
	write(w, "  cmovgq %rdi, %rax", "cap = max(4, len)")
	write(w, "  movq %rax, 8(%rsp)", "cap")
	write(w, "  movq $32, %rdi", "header size")
	write(w, "  call __alloc")
	write(w, "  movq %rax, 16(%rsp)", "hdr")
	write(w, "  movq 8(%rsp), %rdi", "cap")
	write(w, "  shlq $4, %rdi", "cap * 16")
	write(w, "  call __alloc")
	write(w, "  movq 16(%rsp), %rdx", "hdr")
	write(w, "  movq $0, (%rdx)", "refcount = 0")
	write(w, "  movq 0(%rsp), %rcx", "len")
	write(w, "  movq %rcx, 8(%rdx)")
	write(w, "  movq 8(%rsp), %rcx", "cap")
	write(w, "  movq %rcx, 16(%rdx)")
	write(w, "  movq %rax, 24(%rdx)", "data_ptr")
	write(w, "  movq %rdx, %rax")
	write(w, "  addq $24, %rsp")
	write(w, "  ret")
	write(w, "")

	// __arr_push(rdi=arrObj, rsi=tag, rdx=payload) -> rax=newLen
	write(w, "__arr_push:")
	write(w, "  subq $40, %rsp", "0:arr 8:tag 16:payload 24:newCap")
	write(w, "  movq %rdi, 0(%rsp)")
	write(w, "  movq %rsi, 8(%rsp)")
	write(w, "  movq %rdx, 16(%rsp)")
	write(w, "  movq 8(%rdi), %r8", "len")
	write(w, "  movq 16(%rdi), %r9", "cap")
	write(w, "  cmpq %r9, %r8")
	write(w, "  jl .Lap_store")
	// Grow: newCap = cap == 0 ? 4 : cap * 2
	write(w, "  movq %r9, %rax")
	write(w, "  shlq $1, %rax")
	write(w, "  testq %rax, %rax")
	write(w, "  jnz .Lap_cap_ok")
	write(w, "  movq $4, %rax")
	write(w, ".Lap_cap_ok:")
	write(w, "  movq %rax, 24(%rsp)")
	write(w, "  movq %rax, %rdi")
	write(w, "  shlq $4, %rdi", "newCap * 16")
	write(w, "  call __alloc", "rax = newData")
	write(w, "  movq 0(%rsp), %r10", "arr")
	write(w, "  movq 24(%r10), %rsi", "oldData")
	write(w, "  movq %rsi, 32(%rsp)", "spill oldData for __free")
	write(w, "  movq %rax, %rdi", "newData")
	write(w, "  movq 8(%r10), %rcx", "len")
	write(w, "  shlq $4, %rcx", "len * 16 bytes")
	write(w, "  cld")
	write(w, "  rep movsb")
	write(w, "  movq 24(%rsp), %rcx")
	write(w, "  movq %rcx, 16(%r10)", "update cap")
	write(w, "  movq %rax, 24(%r10)", "update data_ptr")
	write(w, "  movq 32(%rsp), %rdi", "oldData")
	write(w, "  call __free", "return old backing buffer to freelist")
	write(w, ".Lap_store:")
	write(w, "  movq 0(%rsp), %r10", "arr")
	write(w, "  movq 8(%r10), %rcx", "len")
	write(w, "  movq 24(%r10), %rax", "data_ptr")
	write(w, "  movq %rcx, %r11")
	write(w, "  shlq $4, %r11", "len * 16")
	write(w, "  movq 8(%rsp), %r8", "val tag")
	write(w, "  movq 16(%rsp), %r9", "val payload")
	write(w, "  movq %r8, (%rax,%r11)")
	write(w, "  movq %r9, 8(%rax,%r11)")
	write(w, "  incq %rcx")
	write(w, "  movq %rcx, 8(%r10)")
	write(w, "  movq %rcx, %rax", "return newLen")
	write(w, "  addq $40, %rsp")
	write(w, "  ret")
	write(w, "")

	// __arr_pop(rdi=arrObj) -> rdx=tag, rax=payload
	write(w, "__arr_pop:")
	write(w, "  movq 8(%rdi), %r8", "len")
	write(w, "  testq %r8, %r8")
	write(w, "  jz __idx_oob")
	write(w, "  decq %r8")
	write(w, "  movq %r8, 8(%rdi)")
	write(w, "  movq 24(%rdi), %r9", "data_ptr")
	write(w, "  shlq $4, %r8")
	write(w, "  movq (%r9,%r8), %rdx", "tag")
	write(w, "  movq 8(%r9,%r8), %rax", "payload")
	write(w, "  ret")
	write(w, "")
}

// emitStrHelpers emits __str_concat, __str_cmp, __str_substr, __str_index, __chr.
func (c *Compiler) emitStrHelpers(w io.Writer) {
	if c.usesStrConcat {
		write(w, "__str_concat:")
		write(w, "  subq $40, %rsp", "5 spills (keep RSP 16-aligned)")
		write(w, "  movq %rdi, 0(%rsp)", "L obj")
		write(w, "  movq %rsi, 8(%rsp)", "R obj")
		write(w, "  movq 8(%rdi), %rax", "lenL")
		write(w, "  movq 8(%rsi), %rdx", "lenR")
		write(w, "  movq %rax, 16(%rsp)", "spill lenL")
		write(w, "  movq %rdx, 24(%rsp)", "spill lenR")
		write(w, "  leaq 16(%rax,%rdx,1), %rdi", "total alloc = 16 + lenL + lenR")
		write(w, "  call __alloc")
		write(w, "  movq %rax, 32(%rsp)", "spill new obj")
		write(w, "  movq $0, (%rax)", "refcount = 0")
		write(w, "  movq 16(%rsp), %rcx", "lenL")
		write(w, "  movq 24(%rsp), %rdx", "lenR")
		write(w, "  leaq (%rcx,%rdx,1), %r8", "total len")
		write(w, "  movq %r8, 8(%rax)", "header.len")
		write(w, "  movq 0(%rsp), %rsi", "L obj")
		write(w, "  addq $16, %rsi", "L bytes")
		write(w, "  leaq 16(%rax), %rdi", "dst")
		write(w, "  cld")
		write(w, "  rep movsb", "copy L")
		write(w, "  movq 8(%rsp), %rsi", "R obj")
		write(w, "  addq $16, %rsi", "R bytes")
		write(w, "  movq 24(%rsp), %rcx", "lenR")
		write(w, "  rep movsb", "copy R")
		write(w, "  movq 32(%rsp), %rax", "return new obj")
		write(w, "  addq $40, %rsp")
		write(w, "  ret")
		write(w, "")
	}
	if c.usesStrCmp {
		write(w, "__str_cmp:")
		write(w, "  movq 8(%rdi), %r8", "lenL")
		write(w, "  movq 8(%rsi), %r9", "lenR")
		write(w, "  movq %r8, %rcx")
		write(w, "  cmpq %r9, %rcx")
		write(w, "  cmovgq %r9, %rcx", "min(lenL, lenR)")
		write(w, "  addq $16, %rdi")
		write(w, "  addq $16, %rsi")
		write(w, ".Lscmp_loop:")
		write(w, "  testq %rcx, %rcx")
		write(w, "  jz .Lscmp_len")
		write(w, "  movzbq (%rdi), %rax")
		write(w, "  movzbq (%rsi), %rdx")
		write(w, "  subq %rdx, %rax")
		write(w, "  jnz .Lscmp_ret")
		write(w, "  incq %rdi")
		write(w, "  incq %rsi")
		write(w, "  decq %rcx")
		write(w, "  jmp .Lscmp_loop")
		write(w, ".Lscmp_len:")
		write(w, "  movq %r8, %rax")
		write(w, "  subq %r9, %rax")
		write(w, ".Lscmp_ret:")
		write(w, "  ret")
		write(w, "")
	}
	if c.usesStrSubstr {
		write(w, "__str_substr:")
		write(w, "  subq $40, %rsp")
		write(w, "  movq 8(%rdi), %r8", "slen")
		write(w, "  testq %rsi, %rsi")
		write(w, "  jns .Lsub_s1")
		write(w, "  xorq %rsi, %rsi", "clamp start >= 0")
		write(w, ".Lsub_s1:")
		write(w, "  cmpq %r8, %rsi")
		write(w, "  jle .Lsub_s2")
		write(w, "  movq %r8, %rsi", "clamp start <= slen")
		write(w, ".Lsub_s2:")
		write(w, "  testq %rdx, %rdx")
		write(w, "  jns .Lsub_l1")
		write(w, "  xorq %rdx, %rdx", "clamp len >= 0")
		write(w, ".Lsub_l1:")
		write(w, "  movq %r8, %r9")
		write(w, "  subq %rsi, %r9", "remaining = slen - start")
		write(w, "  cmpq %r9, %rdx")
		write(w, "  jle .Lsub_l2")
		write(w, "  movq %r9, %rdx", "clamp len <= remaining")
		write(w, ".Lsub_l2:")
		write(w, "  movq %rdi, 0(%rsp)")
		write(w, "  movq %rsi, 8(%rsp)")
		write(w, "  movq %rdx, 16(%rsp)")
		write(w, "  leaq 16(%rdx), %rdi", "alloc = 16 + len")
		write(w, "  call __alloc")
		write(w, "  movq %rax, 24(%rsp)")
		write(w, "  movq $0, (%rax)")
		write(w, "  movq 16(%rsp), %rcx")
		write(w, "  movq %rcx, 8(%rax)")
		write(w, "  movq 0(%rsp), %rsi")
		write(w, "  addq $16, %rsi")
		write(w, "  addq 8(%rsp), %rsi")
		write(w, "  leaq 16(%rax), %rdi")
		write(w, "  cld")
		write(w, "  rep movsb")
		write(w, "  movq 24(%rsp), %rax")
		write(w, "  addq $40, %rsp")
		write(w, "  ret")
		write(w, "")
	}
	if c.usesStrIndex {
		write(w, "__str_index:")
		write(w, "  movq 8(%rdi), %r8", "slen")
		write(w, "  movq 8(%rsi), %r9", "sublen")
		write(w, "  testq %r9, %r9")
		write(w, "  jnz .Lsidx_nonempty")
		write(w, "  xorq %rax, %rax", "empty sub -> 0")
		write(w, "  ret")
		write(w, ".Lsidx_nonempty:")
		write(w, "  cmpq %r8, %r9")
		write(w, "  jg .Lsidx_notfound")
		write(w, "  movq %r8, %r10")
		write(w, "  subq %r9, %r10", "maxStart = slen - sublen")
		write(w, "  addq $16, %rdi")
		write(w, "  addq $16, %rsi")
		write(w, "  xorq %rax, %rax", "i = 0")
		write(w, ".Lsidx_outer:")
		write(w, "  cmpq %r10, %rax")
		write(w, "  jg .Lsidx_notfound")
		write(w, "  leaq (%rdi,%rax,1), %r11")
		write(w, "  xorq %rcx, %rcx", "j = 0")
		write(w, ".Lsidx_inner:")
		write(w, "  cmpq %r9, %rcx")
		write(w, "  je .Lsidx_found")
		write(w, "  movb (%r11,%rcx,1), %dl")
		write(w, "  cmpb (%rsi,%rcx,1), %dl")
		write(w, "  jne .Lsidx_next")
		write(w, "  incq %rcx")
		write(w, "  jmp .Lsidx_inner")
		write(w, ".Lsidx_next:")
		write(w, "  incq %rax")
		write(w, "  jmp .Lsidx_outer")
		write(w, ".Lsidx_found:")
		write(w, "  ret")
		write(w, ".Lsidx_notfound:")
		write(w, "  movq $-1, %rax")
		write(w, "  ret")
		write(w, "")
	}
	if c.usesChr {
		write(w, "__chr:")
		write(w, "  subq $24, %rsp", "buf(8) + len(8) + obj(8)")
		write(w, "  testq %rdi, %rdi")
		write(w, "  js .Lchr_repl")
		write(w, "  cmpq $0x10FFFF, %rdi")
		write(w, "  jbe .Lchr_ok")
		write(w, ".Lchr_repl:")
		write(w, "  movq $0xFFFD, %rdi")
		write(w, ".Lchr_ok:")
		write(w, "  cmpq $0x7F, %rdi")
		write(w, "  ja .Lchr_2")
		write(w, "  movb %dil, 0(%rsp)")
		write(w, "  movq $1, 8(%rsp)")
		write(w, "  jmp .Lchr_alloc")
		write(w, ".Lchr_2:")
		write(w, "  cmpq $0x7FF, %rdi")
		write(w, "  ja .Lchr_3")
		write(w, "  movq %rdi, %rax")
		write(w, "  shrq $6, %rax")
		write(w, "  orq $0xC0, %rax")
		write(w, "  movb %al, 0(%rsp)")
		write(w, "  movq %rdi, %rax")
		write(w, "  andq $0x3F, %rax")
		write(w, "  orq $0x80, %rax")
		write(w, "  movb %al, 1(%rsp)")
		write(w, "  movq $2, 8(%rsp)")
		write(w, "  jmp .Lchr_alloc")
		write(w, ".Lchr_3:")
		write(w, "  cmpq $0xFFFF, %rdi")
		write(w, "  ja .Lchr_4")
		write(w, "  movq %rdi, %rax")
		write(w, "  shrq $12, %rax")
		write(w, "  orq $0xE0, %rax")
		write(w, "  movb %al, 0(%rsp)")
		write(w, "  movq %rdi, %rax")
		write(w, "  shrq $6, %rax")
		write(w, "  andq $0x3F, %rax")
		write(w, "  orq $0x80, %rax")
		write(w, "  movb %al, 1(%rsp)")
		write(w, "  movq %rdi, %rax")
		write(w, "  andq $0x3F, %rax")
		write(w, "  orq $0x80, %rax")
		write(w, "  movb %al, 2(%rsp)")
		write(w, "  movq $3, 8(%rsp)")
		write(w, "  jmp .Lchr_alloc")
		write(w, ".Lchr_4:")
		write(w, "  movq %rdi, %rax")
		write(w, "  shrq $18, %rax")
		write(w, "  orq $0xF0, %rax")
		write(w, "  movb %al, 0(%rsp)")
		write(w, "  movq %rdi, %rax")
		write(w, "  shrq $12, %rax")
		write(w, "  andq $0x3F, %rax")
		write(w, "  orq $0x80, %rax")
		write(w, "  movb %al, 1(%rsp)")
		write(w, "  movq %rdi, %rax")
		write(w, "  shrq $6, %rax")
		write(w, "  andq $0x3F, %rax")
		write(w, "  orq $0x80, %rax")
		write(w, "  movb %al, 2(%rsp)")
		write(w, "  movq %rdi, %rax")
		write(w, "  andq $0x3F, %rax")
		write(w, "  orq $0x80, %rax")
		write(w, "  movb %al, 3(%rsp)")
		write(w, "  movq $4, 8(%rsp)")
		write(w, ".Lchr_alloc:")
		write(w, "  movq 8(%rsp), %rdi")
		write(w, "  addq $16, %rdi")
		write(w, "  call __alloc")
		write(w, "  movq %rax, 16(%rsp)")
		write(w, "  movq $0, (%rax)")
		write(w, "  movq 8(%rsp), %rcx")
		write(w, "  movq %rcx, 8(%rax)")
		write(w, "  movq %rsp, %rsi")
		write(w, "  leaq 16(%rax), %rdi")
		write(w, "  cld")
		write(w, "  rep movsb")
		write(w, "  movq 16(%rsp), %rax")
		write(w, "  addq $24, %rsp")
		write(w, "  ret")
		write(w, "")
	}
}

func (c *Compiler) emitIOHelpers(w io.Writer) {
	if c.usesReadFile || c.usesWriteFile {
		// __cstr_copy(rdi=strObj) -> rax=__pathbuf (NUL-terminated)
		write(w, "__cstr_copy:")
		write(w, "  movq 8(%rdi), %rcx", "len")
		write(w, fmt.Sprintf("  cmpq $%d, %%rcx", pathBufSize), "fit in __pathbuf?")
		write(w, "  jae __io_err")
		write(w, "  leaq 16(%rdi), %rsi", "src")
		write(w, "  leaq __pathbuf(%rip), %rdi", "dst")
		write(w, "  movq %rdi, %rax", "return ptr")
		write(w, "  cld")
		write(w, "  rep movsb")
		write(w, "  movb $0, (%rdi)", "NUL terminator")
		write(w, "  ret")
		write(w, "")
	}
	if c.usesReadline {
		if c.goos() == "windows" {
			c.emitReadlineWindows(w)
		} else {
			write(w, "__readline:")
			write(w, "  subq $24, %rsp", "0:len 8:ch 16:obj")
			write(w, "  movq $0, 0(%rsp)", "len = 0")
			write(w, ".Lrl_loop:")
			write(w, "  movq 0(%rsp), %rax")
			write(w, fmt.Sprintf("  cmpq $%d, %%rax", ioBufSize))
			write(w, "  jae .Lrl_done")
			write(w, "  xorq %rdi, %rdi", "stdin (fd 0)")
			write(w, "  leaq 8(%rsp), %rsi", "&ch")
			write(w, "  movq $1, %rdx", "count = 1")
			if c.goos() == "darwin" {
				write(w, "  call _read")
			} else {
				write(w, "  xorq %rax, %rax", "SYS_read")
				write(w, "  syscall")
			}
			write(w, "  cmpq $1, %rax", "read 1 byte?")
			write(w, "  jne .Lrl_done")
			write(w, "  movzbq 8(%rsp), %rax")
			write(w, "  cmpb $10, %al", "'\\n'?")
			write(w, "  je .Lrl_strip_cr")
			write(w, "  movq 0(%rsp), %rcx")
			write(w, "  leaq __iobuf(%rip), %rdx")
			write(w, "  movb %al, (%rdx,%rcx,1)")
			write(w, "  incq %rcx")
			write(w, "  movq %rcx, 0(%rsp)")
			write(w, "  jmp .Lrl_loop")
			write(w, ".Lrl_strip_cr:")
			write(w, "  movq 0(%rsp), %rcx")
			write(w, "  testq %rcx, %rcx")
			write(w, "  jz .Lrl_done")
			write(w, "  leaq __iobuf(%rip), %rdx")
			write(w, "  cmpb $13, -1(%rdx,%rcx,1)", "trailing '\\r'?")
			write(w, "  jne .Lrl_done")
			write(w, "  decq %rcx")
			write(w, "  movq %rcx, 0(%rsp)")
			write(w, ".Lrl_done:")
			write(w, "  movq 0(%rsp), %rdi")
			write(w, "  addq $16, %rdi")
			write(w, "  call __alloc")
			write(w, "  movq %rax, 16(%rsp)")
			write(w, "  movq $0, (%rax)")
			write(w, "  movq 0(%rsp), %rcx")
			write(w, "  movq %rcx, 8(%rax)")
			write(w, "  leaq __iobuf(%rip), %rsi")
			write(w, "  leaq 16(%rax), %rdi")
			write(w, "  cld")
			write(w, "  rep movsb")
			write(w, "  movq 16(%rsp), %rax")
			write(w, "  addq $24, %rsp")
			write(w, "  ret")
			write(w, "")
		}
	}
	if c.usesReadFile {
		if c.goos() == "windows" {
			c.emitReadFileWindows(w)
		} else {
			write(w, "__read_file:")
			write(w, "  subq $24, %rsp", "0:fd 8:total 16:obj")
			write(w, "  call __cstr_copy", "rax = __pathbuf")
			write(w, "  movq %rax, %rdi", "path")
			write(w, "  xorq %rsi, %rsi", "O_RDONLY")
			write(w, "  xorq %rdx, %rdx", "mode = 0")
			if c.goos() == "darwin" {
				write(w, "  call _open")
			} else {
				write(w, "  movq $2, %rax", "SYS_open")
				write(w, "  syscall")
			}
			write(w, "  testq %rax, %rax")
			write(w, "  js __io_err")
			write(w, "  movq %rax, 0(%rsp)", "spill fd")
			write(w, "  movq $0, 8(%rsp)", "total = 0")
			write(w, ".Lrf_loop:")
			write(w, "  movq 8(%rsp), %rcx")
			write(w, fmt.Sprintf("  movq $%d, %%rdx", ioBufSize))
			write(w, "  subq %rcx, %rdx", "remaining")
			write(w, "  jle .Lrf_close")
			write(w, "  leaq __iobuf(%rip), %rsi")
			write(w, "  addq %rcx, %rsi")
			write(w, "  movq 0(%rsp), %rdi", "fd")
			if c.goos() == "darwin" {
				write(w, "  call _read")
			} else {
				write(w, "  xorq %rax, %rax", "SYS_read")
				write(w, "  syscall")
			}
			write(w, "  testq %rax, %rax")
			write(w, "  js __io_err")
			write(w, "  jz .Lrf_close")
			write(w, "  addq %rax, 8(%rsp)")
			write(w, "  jmp .Lrf_loop")
			write(w, ".Lrf_close:")
			write(w, "  movq 0(%rsp), %rdi")
			if c.goos() == "darwin" {
				write(w, "  call _close")
			} else {
				write(w, "  movq $3, %rax", "SYS_close")
				write(w, "  syscall")
			}
			write(w, "  movq 8(%rsp), %rdi")
			write(w, "  addq $16, %rdi")
			write(w, "  call __alloc")
			write(w, "  movq %rax, 16(%rsp)")
			write(w, "  movq $0, (%rax)")
			write(w, "  movq 8(%rsp), %rcx")
			write(w, "  movq %rcx, 8(%rax)")
			write(w, "  leaq __iobuf(%rip), %rsi")
			write(w, "  leaq 16(%rax), %rdi")
			write(w, "  cld")
			write(w, "  rep movsb")
			write(w, "  movq 16(%rsp), %rax")
			write(w, "  addq $24, %rsp")
			write(w, "  ret")
			write(w, "")
		}
	}
	if c.usesWriteFile {
		if c.goos() == "windows" {
			c.emitWriteFileWindows(w)
		} else {
			write(w, "__write_file:")
			write(w, "  subq $24, %rsp", "0:content 8:fd 16:len")
			write(w, "  movq %rsi, 0(%rsp)", "spill content obj")
			write(w, "  call __cstr_copy", "rax = __pathbuf")
			write(w, "  movq %rax, %rdi", "path")
			if c.goos() == "darwin" {
				write(w, "  movq $0x601, %rsi", "O_WRONLY|O_CREAT|O_TRUNC (macOS)")
				write(w, "  movq $0x1a4, %rdx", "0644")
				write(w, "  call _open")
			} else {
				write(w, "  movq $0x241, %rsi", "O_WRONLY|O_CREAT|O_TRUNC")
				write(w, "  movq $0x1a4, %rdx", "0644")
				write(w, "  movq $2, %rax", "SYS_open")
				write(w, "  syscall")
			}
			write(w, "  testq %rax, %rax")
			write(w, "  js __io_err")
			write(w, "  movq %rax, 8(%rsp)", "spill fd")
			write(w, "  movq 0(%rsp), %rcx", "content obj")
			write(w, "  movq 8(%rcx), %rdx", "len")
			write(w, "  movq %rdx, 16(%rsp)", "spill len")
			write(w, "  leaq 16(%rcx), %rsi", "bytes")
			write(w, "  movq %rax, %rdi", "fd")
			if c.goos() == "darwin" {
				write(w, "  call _write")
			} else {
				write(w, "  movq $1, %rax", "SYS_write")
				write(w, "  syscall")
			}
			write(w, "  testq %rax, %rax")
			write(w, "  js __io_err")
			write(w, "  movq 8(%rsp), %rdi")
			if c.goos() == "darwin" {
				write(w, "  call _close")
			} else {
				write(w, "  movq $3, %rax", "SYS_close")
				write(w, "  syscall")
			}
			write(w, "  movq 16(%rsp), %rax", "return bytes written")
			write(w, "  addq $24, %rsp")
			write(w, "  ret")
			write(w, "")
		}
	}
}

func (c *Compiler) emitReadlineWindows(w io.Writer) {
	write(w, "__readline:")
	write(w, "  subq $72, %rsp", "shadow(32)+arg5(8)+spills(32)")
	write(w, "  movq $-10, %rcx", "STD_INPUT_HANDLE")
	write(w, "  call GetStdHandle")
	write(w, "  movq %rax, 40(%rsp)", "handle")
	write(w, "  movq $0, 48(%rsp)", "len = 0")
	write(w, ".Lrl_loop:")
	write(w, "  movq 48(%rsp), %rax")
	write(w, fmt.Sprintf("  cmpq $%d, %%rax", ioBufSize))
	write(w, "  jae .Lrl_done")
	write(w, "  movq 40(%rsp), %rcx")
	write(w, "  leaq 56(%rsp), %rdx", "&ch")
	write(w, "  movq $1, %r8")
	write(w, "  leaq written(%rip), %r9")
	write(w, "  movq $0, 32(%rsp)")
	write(w, "  call ReadFile")
	write(w, "  testq %rax, %rax")
	write(w, "  jz .Lrl_done")
	write(w, "  movl written(%rip), %eax")
	write(w, "  testl %eax, %eax")
	write(w, "  jz .Lrl_done")
	write(w, "  movzbq 56(%rsp), %rax")
	write(w, "  cmpb $10, %al")
	write(w, "  je .Lrl_strip_cr")
	write(w, "  movq 48(%rsp), %rcx")
	write(w, "  leaq __iobuf(%rip), %rdx")
	write(w, "  movb %al, (%rdx,%rcx,1)")
	write(w, "  incq %rcx")
	write(w, "  movq %rcx, 48(%rsp)")
	write(w, "  jmp .Lrl_loop")
	write(w, ".Lrl_strip_cr:")
	write(w, "  movq 48(%rsp), %rcx")
	write(w, "  testq %rcx, %rcx")
	write(w, "  jz .Lrl_done")
	write(w, "  leaq __iobuf(%rip), %rdx")
	write(w, "  cmpb $13, -1(%rdx,%rcx,1)")
	write(w, "  jne .Lrl_done")
	write(w, "  decq %rcx")
	write(w, "  movq %rcx, 48(%rsp)")
	write(w, ".Lrl_done:")
	write(w, "  movq 48(%rsp), %rdi")
	write(w, "  addq $16, %rdi")
	write(w, "  call __alloc")
	write(w, "  movq %rax, 64(%rsp)")
	write(w, "  movq $0, (%rax)")
	write(w, "  movq 48(%rsp), %rcx")
	write(w, "  movq %rcx, 8(%rax)")
	write(w, "  leaq __iobuf(%rip), %rsi")
	write(w, "  leaq 16(%rax), %rdi")
	write(w, "  cld")
	write(w, "  rep movsb")
	write(w, "  movq 64(%rsp), %rax")
	write(w, "  addq $72, %rsp")
	write(w, "  ret")
	write(w, "")
}

func (c *Compiler) emitReadFileWindows(w io.Writer) {
	write(w, "__read_file:")
	write(w, "  subq $88, %rsp", "shadow+args(56)+spills(32)")
	write(w, "  call __cstr_copy")
	write(w, "  movq %rax, %rcx", "lpFileName")
	write(w, "  movl $0x80000000, %edx", "GENERIC_READ")
	write(w, "  movq $1, %r8", "FILE_SHARE_READ")
	write(w, "  xorq %r9, %r9", "NULL")
	write(w, "  movq $3, 32(%rsp)", "OPEN_EXISTING")
	write(w, "  movq $0x80, 40(%rsp)", "FILE_ATTRIBUTE_NORMAL")
	write(w, "  movq $0, 48(%rsp)", "NULL")
	write(w, "  call CreateFileA")
	write(w, "  cmpq $-1, %rax")
	write(w, "  je __io_err")
	write(w, "  movq %rax, 56(%rsp)", "handle")
	write(w, "  movq $0, 64(%rsp)", "total = 0")
	write(w, ".Lrf_loop:")
	write(w, "  movq 64(%rsp), %rcx")
	write(w, fmt.Sprintf("  movq $%d, %%r8", ioBufSize))
	write(w, "  subq %rcx, %r8")
	write(w, "  jle .Lrf_close")
	write(w, "  leaq __iobuf(%rip), %rdx")
	write(w, "  addq %rcx, %rdx")
	write(w, "  movq 56(%rsp), %rcx")
	write(w, "  leaq written(%rip), %r9")
	write(w, "  movq $0, 32(%rsp)")
	write(w, "  call ReadFile")
	write(w, "  testq %rax, %rax")
	write(w, "  jz .Lrf_close")
	write(w, "  movl written(%rip), %eax")
	write(w, "  testl %eax, %eax")
	write(w, "  jz .Lrf_close")
	write(w, "  addq %rax, 64(%rsp)")
	write(w, "  jmp .Lrf_loop")
	write(w, ".Lrf_close:")
	write(w, "  movq 56(%rsp), %rcx")
	write(w, "  call CloseHandle")
	write(w, "  movq 64(%rsp), %rdi")
	write(w, "  addq $16, %rdi")
	write(w, "  call __alloc")
	write(w, "  movq %rax, 72(%rsp)")
	write(w, "  movq $0, (%rax)")
	write(w, "  movq 64(%rsp), %rcx")
	write(w, "  movq %rcx, 8(%rax)")
	write(w, "  leaq __iobuf(%rip), %rsi")
	write(w, "  leaq 16(%rax), %rdi")
	write(w, "  cld")
	write(w, "  rep movsb")
	write(w, "  movq 72(%rsp), %rax")
	write(w, "  addq $88, %rsp")
	write(w, "  ret")
	write(w, "")
}

func (c *Compiler) emitWriteFileWindows(w io.Writer) {
	write(w, "__write_file:")
	write(w, "  subq $88, %rsp", "shadow+args(56)+spills(32)")
	write(w, "  movq %rsi, 56(%rsp)", "content obj")
	write(w, "  call __cstr_copy")
	write(w, "  movq %rax, %rcx", "lpFileName")
	write(w, "  movq $0x40000000, %rdx", "GENERIC_WRITE")
	write(w, "  xorq %r8, %r8")
	write(w, "  xorq %r9, %r9")
	write(w, "  movq $2, 32(%rsp)", "CREATE_ALWAYS")
	write(w, "  movq $0x80, 40(%rsp)", "FILE_ATTRIBUTE_NORMAL")
	write(w, "  movq $0, 48(%rsp)")
	write(w, "  call CreateFileA")
	write(w, "  cmpq $-1, %rax")
	write(w, "  je __io_err")
	write(w, "  movq %rax, 64(%rsp)", "handle")
	write(w, "  movq 56(%rsp), %r10", "content obj")
	write(w, "  movq 8(%r10), %r8", "len")
	write(w, "  movq %r8, 72(%rsp)", "spill len")
	write(w, "  leaq 16(%r10), %rdx", "bytes")
	write(w, "  movq %rax, %rcx", "handle")
	write(w, "  leaq written(%rip), %r9")
	write(w, "  movq $0, 32(%rsp)")
	write(w, "  call WriteFile")
	write(w, "  movq 64(%rsp), %rcx")
	write(w, "  call CloseHandle")
	write(w, "  movq 72(%rsp), %rax", "return len")
	write(w, "  addq $88, %rsp")
	write(w, "  ret")
	write(w, "")
}

// __rand() -> rax = non-negative 63-bit random int. Linux: SYS_getrandom
// (318) into an 8-byte stack buffer. Windows: SystemFunction036 (RtlGenRandom)
// from advapi32.dll. Top bit is cleared so the result fits in a signed int.
func (c *Compiler) emitRand(w io.Writer) {
	if !c.usesRand {
		return
	}
	if c.goos() == "windows" {
		write(w, "__rand:")
		write(w, "  subq $40, %rsp", "32 shadow + 8 buffer (RSP 16-aligned)")
		write(w, "  leaq 32(%rsp), %rcx", "RandomBuffer ptr (above shadow)")
		write(w, "  movq $8, %rdx", "RandomBufferLength = 8")
		write(w, "  call SystemFunction036", "RtlGenRandom")
		write(w, "  movq 32(%rsp), %rax", "Load 8 random bytes")
		write(w, "  shrq $1, %rax", "Clear top bit -> non-negative")
		write(w, "  addq $40, %rsp", "Restore stack")
		write(w, "  ret", "Return")
		write(w, "")
		return
	}
	if c.goos() == "darwin" {
		write(w, "__rand:")
		write(w, "  subq $24, %rsp", "8B buffer + 16B align")
		write(w, "  movq %rsp, %rdi", "buf = rsp")
		write(w, "  movq $8, %rsi", "nbytes = 8")
		write(w, "  call _arc4random_buf")
		write(w, "  movq (%rsp), %rax", "Load 8 random bytes")
		write(w, "  shrq $1, %rax", "Clear top bit -> non-negative")
		write(w, "  addq $24, %rsp")
		write(w, "  ret")
		write(w, "")
		return
	}
	write(w, "__rand:")
	write(w, "  subq $16, %rsp", "8-byte buffer + 8 align")
	write(w, "  movq %rsp, %rdi", "buf = rsp")
	write(w, "  movq $8, %rsi", "buflen = 8")
	write(w, "  xorq %rdx, %rdx", "flags = 0")
	write(w, "  movq $318, %rax", "SYS_getrandom")
	write(w, "  syscall", "Call kernel")
	write(w, "  movq (%rsp), %rax", "Load 8 random bytes")
	write(w, "  shrq $1, %rax", "Clear top bit -> non-negative")
	write(w, "  addq $16, %rsp", "Restore stack")
	write(w, "  ret", "Return")
	write(w, "")
}

func (c *Compiler) emitData(w io.Writer) {
	if len(c.strLits) == 0 && !c.usesPrintStr && !c.usesArg && !c.usesPanic && !c.usesHeap() && !c.usesStrToFloat && !c.usesFloatRender() && !c.usesOpTypeErr && !c.usesNegShift && !c.usesSqrtNeg && !c.usesIdxOob && !c.usesIOErr {
		return
	}
	write(w, ".data")
	for i, s := range c.strLits {
		write(w, fmt.Sprintf(".Lstr_%d:", i))
		write(w, ".quad 0", "refcount placeholder")
		write(w, fmt.Sprintf(".quad %d", len(s)), "len")
		write(w, fmt.Sprintf(".ascii %q", s))
	}
	if c.usesPrintStr || c.usesPanic || c.usesHeap() {
		write(w, ".Lnl:")
		write(w, `.ascii "\n"`)
	}
	if c.usesPrintStr {
		write(w, ".Lsp:")
		write(w, `.ascii " "`)
	}
	if c.usesPrint {
		write(w, ".Llbrack:")
		write(w, `.ascii "["`)
		write(w, ".Lrbrack:")
		write(w, `.ascii "]"`)
		write(w, ".Lcomma_sp:")
		write(w, `.ascii ", "`)
	}
	if c.usesArg {
		write(w, ".Lerr_oob:")
		write(w, `.ascii "arg out of range\n"`)
	}
	if c.usesPanic || c.usesHeap() {
		write(w, ".Lerr_div:")
		write(w, `.ascii "division by zero"`)
	}
	if c.usesOpTypeErr {
		write(w, ".Lerr_optype:")
		write(w, `.ascii "invalid operand types"`)
	}
	if c.usesNegShift {
		write(w, ".Lerr_negshift:")
		write(w, `.ascii "negative shift amount"`)
	}
	if c.usesSqrtNeg {
		write(w, ".Lerr_sqrt:")
		write(w, `.ascii "sqrt of negative number"`)
	}
	if c.usesIdxOob {
		write(w, ".Lerr_idx:")
		write(w, `.ascii "index out of range"`)
	}
	if c.usesIOErr {
		write(w, ".Lerr_io:")
		write(w, `.ascii "io error"`)
	}
	if c.usesHeap() {
		write(w, ".Lerr_oom:")
		write(w, `.ascii "out of memory"`)
	}
	if c.usesStrToFloat {
		write(w, ".Lerr_float:")
		write(w, `.ascii "invalid float syntax"`)
		write(w, ".align 8")
		write(w, ".Latof_one:")
		write(w, ".double 1.0")
		write(w, ".Latof_ten:")
		write(w, ".double 10.0")
		write(w, ".Latof_neg_one:")
		write(w, ".double -1.0")
	}
	if c.usesFloatRender() {
		write(w, ".align 8")
		write(w, ".Lpf_neg_one:")
		write(w, ".double -1.0")
		write(w, ".Lpf_scale:")
		write(w, fmt.Sprintf(".double %d.0", floatPrintScale()))
	}
}
