package mame

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestLex(t *testing.T) {
	tests := []struct {
		input string
		want  []TokenType
	}{
		{"==", []TokenType{TOK_EQ, TOK_EOF}},
		{"!=", []TokenType{TOK_NE, TOK_EOF}},
		{"<", []TokenType{TOK_LT, TOK_EOF}},
		{"<=", []TokenType{TOK_LE, TOK_EOF}},
		{">", []TokenType{TOK_GT, TOK_EOF}},
		{">=", []TokenType{TOK_GE, TOK_EOF}},
		{"=", []TokenType{TOK_ASSIGN, TOK_EOF}},
		{"a==b", []TokenType{TOK_IDENT, TOK_EQ, TOK_IDENT, TOK_EOF}},
		{"x=1", []TokenType{TOK_IDENT, TOK_ASSIGN, TOK_NUM, TOK_EOF}},
		{"1<=2", []TokenType{TOK_NUM, TOK_LE, TOK_NUM, TOK_EOF}},
		{"a>=b", []TokenType{TOK_IDENT, TOK_GE, TOK_IDENT, TOK_EOF}},
		{"-1", []TokenType{TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"- -1", []TokenType{TOK_MINUS, TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"0--1", []TokenType{TOK_NUM, TOK_MINUS, TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"0- -1", []TokenType{TOK_NUM, TOK_MINUS, TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"(-1)", []TokenType{TOK_LPAREN, TOK_MINUS, TOK_NUM, TOK_RPAREN, TOK_EOF}},
		{"x=-1", []TokenType{TOK_IDENT, TOK_ASSIGN, TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"a-1", []TokenType{TOK_IDENT, TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"-x", []TokenType{TOK_MINUS, TOK_IDENT, TOK_EOF}},
		{`"Fizz"`, []TokenType{TOK_STRING, TOK_EOF}},
		{`"a\nb"`, []TokenType{TOK_STRING, TOK_EOF}},
		{`println("Fizz")`, []TokenType{TOK_IDENT, TOK_LPAREN, TOK_STRING, TOK_RPAREN, TOK_EOF}},
		{"# all comment", []TokenType{TOK_EOF}},
		{"x # tail", []TokenType{TOK_IDENT, TOK_EOF}},
		{"# c\nx", []TokenType{TOK_SEMI, TOK_IDENT, TOK_EOF}},
		{"x=1 # tail\ny=2", []TokenType{TOK_IDENT, TOK_ASSIGN, TOK_NUM, TOK_SEMI, TOK_IDENT, TOK_ASSIGN, TOK_NUM, TOK_EOF}},
		{"x1=1", []TokenType{TOK_IDENT, TOK_ASSIGN, TOK_NUM, TOK_EOF}},
		{"y2", []TokenType{TOK_IDENT, TOK_EOF}},
		{"foo123bar", []TokenType{TOK_IDENT, TOK_EOF}},
		{"_x", []TokenType{TOK_IDENT, TOK_EOF}},
		{"a_b", []TokenType{TOK_IDENT, TOK_EOF}},
		{"x1-1", []TokenType{TOK_IDENT, TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"x_-1", []TokenType{TOK_IDENT, TOK_MINUS, TOK_NUM, TOK_EOF}},
		{"1<<2", []TokenType{TOK_NUM, TOK_SHL, TOK_NUM, TOK_EOF}},
		{"1>>2", []TokenType{TOK_NUM, TOK_SHR, TOK_NUM, TOK_EOF}},
		{"a<<b", []TokenType{TOK_IDENT, TOK_SHL, TOK_IDENT, TOK_EOF}},
		{"1 << 2", []TokenType{TOK_NUM, TOK_SHL, TOK_NUM, TOK_EOF}},
		{"1<=2<<1", []TokenType{TOK_NUM, TOK_LE, TOK_NUM, TOK_SHL, TOK_NUM, TOK_EOF}},
		{"a&&b||!c", []TokenType{TOK_IDENT, TOK_AND, TOK_IDENT, TOK_OR, TOK_NOT, TOK_IDENT, TOK_EOF}},
		{"a&b|c^~d", []TokenType{TOK_IDENT, TOK_BITAND, TOK_IDENT, TOK_BITOR, TOK_IDENT, TOK_BITXOR, TOK_BITNOT, TOK_IDENT, TOK_EOF}},
		{"0xff+0b1010+0o77+'A'", []TokenType{TOK_NUM, TOK_PLUS, TOK_NUM, TOK_PLUS, TOK_NUM, TOK_PLUS, TOK_NUM, TOK_EOF}},
		{"x+=1;x-=2;x*=3;x/=4;x%=5;x<<=1;x>>=1", []TokenType{
			TOK_IDENT, TOK_PLUS_ASSIGN, TOK_NUM, TOK_SEMI,
			TOK_IDENT, TOK_MINUS_ASSIGN, TOK_NUM, TOK_SEMI,
			TOK_IDENT, TOK_MUL_ASSIGN, TOK_NUM, TOK_SEMI,
			TOK_IDENT, TOK_DIV_ASSIGN, TOK_NUM, TOK_SEMI,
			TOK_IDENT, TOK_MOD_ASSIGN, TOK_NUM, TOK_SEMI,
			TOK_IDENT, TOK_SHL_ASSIGN, TOK_NUM, TOK_SEMI,
			TOK_IDENT, TOK_SHR_ASSIGN, TOK_NUM, TOK_EOF,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			c := NewCompiler(tt.input)
			c.Lex()
			got := make([]TokenType, len(c.tokens))
			for i, tok := range c.tokens {
				got[i] = tok.Type
			}
			if len(got) != len(tt.want) {
				t.Fatalf("Lex(%q) = %v, want %v", tt.input, got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("Lex(%q)[%d] = %d, want %d", tt.input, i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestLexString(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{`"Fizz"`, "Fizz"},
		{`"a\nb"`, "a\nb"},
		{`"\\"`, `\`},
		{`"\""`, `"`},
		{`"\t"`, "\t"},
	}
	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			c := NewCompiler(tt.input)
			c.Lex()
			if c.tokens[0].Type != TOK_STRING {
				t.Fatalf("Lex(%q) first token = %s, want TOK_STRING", tt.input, c.tokens[0].Type)
			}
			if c.tokens[0].Name != tt.want {
				t.Errorf("Lex(%q) string = %q, want %q", tt.input, c.tokens[0].Name, tt.want)
			}
		})
	}
}

func TestEval(t *testing.T) {
	tests := []struct {
		expr string
		args []string
		want int
	}{
		{"1+2", nil, 3},
		{"2+3*4", nil, 14},
		{"(2+3)*4", nil, 20},
		{"20/4+2", nil, 7},
		{"1+2-3+4", nil, 4},
		{"10-2*3", nil, 4},
		{"10%3", nil, 1},
		{"15%5", nil, 0},
		{"100%7+1", nil, 3},
		{"x=10;x+5", nil, 15},
		{"x=2;y=3;x*y+1", nil, 7},
		{"x=5;x=x+1;x*2", nil, 12},
		{"int(arg(1))+5", []string{"10"}, 15},
		{"int(arg(1))*int(arg(2))", []string{"3", "4"}, 12},
		{"x=int(arg(1));x*2+1", []string{"7"}, 15},
		{"x=int(arg(1))\ny=int(arg(2))\nx*y+1\n", []string{"6", "7"}, 43},
		{"narg()", []string{}, 0},
		{"narg()", []string{"1", "2", "3"}, 3},
		{"i=1;s=0;while i<=narg() {s=s+int(arg(i));i=i+1};s", []string{"10", "20", "30"}, 60},
		{`int("42")`, nil, 42},
		{`int("-7")`, nil, -7},
		{`int("0")`, nil, 0},
		{`int(str(42))`, nil, 42},
		{`int(str(-7))`, nil, -7},
		{`int(str(0))`, nil, 0},
		{`int(str(1+2*3))`, nil, 7},
		{`int(7)`, nil, 7},
		{`int(float("3.7"))`, nil, 3},
		{`int(float("-3.7"))`, nil, -3},
		{`int(float(int("99")))`, nil, 99},
		{`int(float("1.2") + 1)`, nil, 2},
		{`int(1 + float("2.5"))`, nil, 3},
		{`int(float("3") * 2)`, nil, 6},
		{`int(float("10") / 4)`, nil, 2},
		{`int(float("1") - float("0.5"))`, nil, 0},
		{`float("1.5") < 2`, nil, 1},
		{`float("1.5") > 2`, nil, 0},
		{`2 == float("2")`, nil, 1},
		{`float("1.5") != 1`, nil, 1},
		{`float("0.5") <= float("0.5")`, nil, 1},
		{`float("0") == 0`, nil, 1},
		{`int(3.14)`, nil, 3},
		{`int(-3.7)`, nil, -3},
		{`int(1.5 + 2.5)`, nil, 4},
		{`int(2.0 * 3.0)`, nil, 6},
		{`int(10.0 / 4.0)`, nil, 2},
		{`1.5 < 2`, nil, 1},
		{`2 == 2.0`, nil, 1},
		{`1.5 != 1.5`, nil, 0},
		{`-0.5 < 0`, nil, 1},
		{`0.1 + 0.2 > 0.3`, nil, 1},
		{`len("Fizz")`, nil, 4},
		{`len("")`, nil, 0},
		{`len("ほげ")`, nil, 6},
		{`x = "abc"; len(x)`, nil, 3},
		{"# comment\n42", nil, 42},
		{"x=1 # tail\nx+2", nil, 3},
		{`println("Fizz")`, nil, 0},
		{"1==1", nil, 1},
		{"1==2", nil, 0},
		{"1!=2", nil, 1},
		{"3<5", nil, 1},
		{"5<=5", nil, 1},
		{"5>5", nil, 0},
		{"5>=5", nil, 1},
		{"15%3==0", nil, 1},
		{"15%4==0", nil, 0},
		{"1+2==3", nil, 1},
		{"if 1 { 7 } else { 9 }", nil, 7},
		{"if 0 { 7 } else { 9 }", nil, 9},
		{"x=5; if x>3 { 100 } else { 0 }", nil, 100},
		{"x=2; if x==1 { 1 } else if x==2 { 22 } else { 3 }", nil, 22},
		{"if 1==1 { x=10; x*2 }", nil, 20},
		{"i=0; s=0; while i<5 { i=i+1; s=s+i }; s", nil, 15},
		{"i=0; while i<3 { i=i+1 }; i", nil, 3},
		{`x = "Fizz"; 42`, nil, 42},
		{`x = "Fizz"; y = "Buzz"; 0`, nil, 0},
		{"i=0; while i<10 { if i==3 { break }; i=i+1 }; i", nil, 3},
		{"i=0; while 1 { i=i+1; if i==5 { break } }; i", nil, 5},
		{"i=0; j=0; while i<3 { k=0; while k<10 { if k==2 { break }; k=k+1 }; j=j+k; i=i+1 }; j", nil, 6},
		{"i=0; while i<5 { i=i+1 }; i", nil, 5},
		{"rand() >= 0", nil, 1},
		{"rand() % 1", nil, 0},
		{"n = rand() % 100; if n>=0 { if n<100 { 1 } else { 0 } } else { 0 }", nil, 1},
		{"1<<4", nil, 16},
		{"1<<0", nil, 1},
		{"256>>3", nil, 32},
		{"-8>>1", nil, -4},
		{"1+2<<3", nil, 24},
		{"1<<2+3", nil, 32},
		{"4<<1==8", nil, 1},
		{"8>>1<5", nil, 1},
		{"x=3; x<<2", nil, 12},
		{"x=64; x>>x>>1", nil, 0},
		{"x=5; -x", nil, -5},
		{"x=5; --x", nil, 5},
		{"x=3; -(x+2)", nil, -5},
		{"x=1.5; -x < 0", nil, 1},
		{"1<<64", nil, 0},
		{"-8>>64", nil, -1},
		{"8>>64", nil, 0},
		{"1 && 1", nil, 1},
		{"1 && 0", nil, 0},
		{"0 && 1", nil, 0},
		{"0 || 1", nil, 1},
		{"0 || 0", nil, 0},
		{"!0", nil, 1},
		{"!5", nil, 0},
		{"!!3", nil, 1},
		{"!0.0", nil, 1},
		{"!-0.0", nil, 1},
		{"!1.5", nil, 0},
		{`!""`, nil, 1},
		{`!"a"`, nil, 0},
		{"0 && (1/0)", nil, 0},
		{"1 || (1/0)", nil, 1},
		{"1 || 0 && 0", nil, 1},
		{"x=10; x+=5; x-=3; x*=2; x/=4; x%=4; x", nil, 2},
		{"x=1; x<<=4; x>>=2; x", nil, 4},
		{"i=0; s=0; while i<5 { i+=1; if i==3 { continue }; s+=i }; s", nil, 12},
		{"s=0; for i=1; i<=5; i+=1 { s+=i }; s", nil, 15},
		{"s=0; for i=1; i<=6; i+=1 { if i%2==0 { continue }; s+=i }; s", nil, 9},
		{"i=0; s=0; for ; i<4; i+=1 { s+=i }; s", nil, 6},
		{"i=0; for i<5 { i+=1 }; i", nil, 5},
		{"i=0; for { i+=1; if i==4 { break } }; i", nil, 4},
		{"0xff", nil, 255},
		{"0x1A_2b", nil, 0x1a2b},
		{"0b1010_0101", nil, 165},
		{"0o755", nil, 493},
		{"1_000_000", nil, 1000000},
		{"'A'", nil, 65},
		{`'\n'`, nil, 10},
		{`'\t'`, nil, 9},
		{`'\''`, nil, 39},
		{"0xff & 0x0f", nil, 15},
		{"0x0f | 0xf0", nil, 255},
		{"0xff ^ 0x0f", nil, 240},
		{"~0", nil, -1},
		{"x=5; ~x", nil, -6},
		{"1 << 3 | 1 << 1", nil, 10},
		{"0xff & 0x0f == 15", nil, 1},
		{"x=0x0f; x|=0xf0; x&=0x3c; x^=0x0c; x", nil, 0x30},
		{"abs(-42)", nil, 42},
		{"abs(42)", nil, 42},
		{"int(abs(-3.5) * 2)", nil, 7},
		{"min(10, 3)", nil, 3},
		{"max(10, 3)", nil, 10},
		{"min(-5, -2)", nil, -5},
		{"int(min(2.5, 3) * 2)", nil, 5},
		{"int(max(2, 3.5) * 2)", nil, 7},
		{"int(sqrt(9))", nil, 3},
		{"int(sqrt(2.25) * 2)", nil, 3},
		{"floor(3.7)", nil, 3},
		{"floor(3.0)", nil, 3},
		{"floor(-3.0)", nil, -3},
		{"floor(-3.2)", nil, -4},
		{"floor(5)", nil, 5},
		{"ceil(3.2)", nil, 4},
		{"ceil(3.0)", nil, 3},
		{"ceil(-3.0)", nil, -3},
		{"ceil(-3.7)", nil, -3},
		{"ceil(5)", nil, 5},
		{`"a" == "a"`, nil, 1},
		{`"a" == "b"`, nil, 0},
		{`"a" != "b"`, nil, 1},
		{`"abc" < "abd"`, nil, 1},
		{`"ab" < "abc"`, nil, 1},
		{`"abc" > "ab"`, nil, 1},
		{`"abc" <= "abc"`, nil, 1},
		{`"abc" >= "abd"`, nil, 0},
		{`len("foo" + "bar")`, nil, 6},
		{`s = "hi"; s += "!"; s == "hi!"`, nil, 1},
		{`substr("abcdef", 2, 3) == "cde"`, nil, 1},
		{`substr("abcdef", 2) == "cdef"`, nil, 1},
		{`substr("abc", -5, 2) == "ab"`, nil, 1},
		{`substr("abc", 1, 99) == "bc"`, nil, 1},
		{`index("hello world", "world")`, nil, 6},
		{`index("hello", "xyz")`, nil, -1},
		{`index("hello", "")`, nil, 0},
		{`byte("ABC", 0)`, nil, 65},
		{`byte("ABC", 2)`, nil, 67},
		{`chr(65) == "A"`, nil, 1},
		{`chr('あ') == "あ"`, nil, 1},
		{`a = [10, 20, 30]; a[1]`, nil, 20},
		{`a = [1, 2, 3]; a[1] = 99; a[1]`, nil, 99},
		{`a = [1, 2, 3]; a[1] += 10; a[1]`, nil, 12},
		{`a = []; push(a, 5); push(a, 6); len(a)`, nil, 2},
		{`a = [1, 2]; pop(a)`, nil, 2},
		{`a = array(5); len(a)`, nil, 5},
		{`a = [[1, 2], [3, 4]]; a[1][0]`, nil, 3},
		{`a = []; !a`, nil, 1},
		{`a = [0]; !a`, nil, 0},
	}

	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			compiler := NewCompiler(tt.expr)
			compiler.Lex()
			got := compiler.Eval(tt.args...)
			if got != tt.want {
				t.Errorf("Eval(%q) = %d, want %d", tt.expr, got, tt.want)
			}
		})
	}
}

func TestEvalStringStorage(t *testing.T) {
	c := NewCompiler(`x = "Fizz"`)
	c.Lex()
	c.Eval()
	v, ok := c.varValues["x"]
	if !ok {
		t.Fatalf("var x not stored")
	}
	if v.Tag != TagStr {
		t.Errorf("x.Tag = %d, want TagStr (%d)", v.Tag, TagStr)
	}
	if v.S != "Fizz" {
		t.Errorf("x.S = %q, want %q", v.S, "Fizz")
	}
}

func TestEvalFloatStorage(t *testing.T) {
	tests := []struct {
		expr string
		want float64
	}{
		{`x = float("3.14")`, 3.14},
		{`x = float("-2.5")`, -2.5},
		{`x = float("+0.5")`, 0.5},
		{`x = float("0")`, 0},
		{`x = float("42")`, 42},
		{`x = float("  -1.25")`, -1.25},
		{`x = float(7)`, 7},
		{`x = float(-3)`, -3},
		{`x = float(float("1.5"))`, 1.5},
		{`x = 3.14`, 3.14},
		{`x = -2.5`, -2.5},
		{`x = 0.0`, 0},
		{`x = 1.5 + 2.5`, 4},
		{`x = 10.0 / 4.0`, 2.5},
		{`y = 1.5; x = -y`, -1.5},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			c := NewCompiler(tt.expr)
			c.Lex()
			c.Eval()
			v, ok := c.varValues["x"]
			if !ok {
				t.Fatalf("var x not stored")
			}
			if v.Tag != TagFloat {
				t.Fatalf("x.Tag = %d, want TagFloat (%d)", v.Tag, TagFloat)
			}
			if v.F != tt.want {
				t.Errorf("x.F = %v, want %v", v.F, tt.want)
			}
		})
	}
}

func TestCompile(t *testing.T) {
	tests := []struct {
		expr string
		args []string
		want int
	}{
		{"println(1+2)", nil, 3},
		{"println(2+3*4)", nil, 14},
		{"println((2+3)*4)", nil, 20},
		{"println(20/4+2)", nil, 7},
		{"println(1+2-3+4)", nil, 4},
		{"println(10-2*3)", nil, 4},
		{"println(10%3)", nil, 1},
		{"println(15%5)", nil, 0},
		{"println(100%7+1)", nil, 3},
		{"x=10;println(x+5)", nil, 15},
		{"x=2;y=3;println(x*y+1)", nil, 7},
		{"x=5;x=x+1;println(x*2)", nil, 12},
		{`println(len("Fizz"))`, nil, 4},
		{`println(len("ほげ"))`, nil, 6},
		{`println(len(arg(1)))`, []string{"hello"}, 5},
		{"println(int(arg(1))+5)", []string{"10"}, 15},
		{"println(int(arg(1))*int(arg(2)))", []string{"3", "4"}, 12},
		{"x=int(arg(1));println(x*2+1)", []string{"7"}, 15},
		{"x=int(arg(1))\ny=int(arg(2))\nprintln(x*y+1)\n", []string{"6", "7"}, 43},
		{"println(narg())", []string{}, 0},
		{"println(narg())", []string{"a", "b", "c"}, 3},
		{"i=1;s=0;while i<=narg() {s=s+int(arg(i));i=i+1};println(s)", []string{"10", "20", "30"}, 60},
		{`println(int("123")+1)`, nil, 124},
		{"println(1==1)", nil, 1},
		{"println(1==2)", nil, 0},
		{"println(15%3==0)", nil, 1},
		{"println(7<5)", nil, 0},
		{"println(3>=3)", nil, 1},
		{"if 1==1 { println(7) } else { println(9) }", nil, 7},
		{"if 1==2 { println(7) } else { println(9) }", nil, 9},
		{"x=2; if x==1 { println(11) } else if x==2 { println(22) } else { println(33) }", nil, 22},
		{"i=15; if i%15==0 { println(15) } else if i%3==0 { println(3) } else { println(0) }", nil, 15},
		{"i=0; s=0; while i<5 { i=i+1; s=s+i }; println(s)", nil, 15},
		{"i=0; while i<3 { i=i+1 }; println(i)", nil, 3},
		{"i=0; while i<10 { if i==3 { break }; i=i+1 }; println(i)", nil, 3},
		{"i=0; while 1 { i=i+1; if i==5 { break } }; println(i)", nil, 5},
		{"i=0; j=0; while i<3 { k=0; while k<10 { if k==2 { break }; k=k+1 }; j=j+k; i=i+1 }; println(j)", nil, 6},
		{`x = float("3.14"); println(42)`, nil, 42},
		{`x = float("-0.5"); println(7)`, nil, 7},
		{`x = float(arg(1)); println(99)`, []string{"1.5"}, 99},
		{`println(int(float("3.7")))`, nil, 3},
		{`println(int(float("-3.7")))`, nil, -3},
		{`println(int(7))`, nil, 7},
		{`println(int("42"))`, nil, 42},
		{`println(int(float("1.2") + 1))`, nil, 2},
		{`println(int(1 + float("2.5")))`, nil, 3},
		{`println(int(float("10") / 4))`, nil, 2},
		{`println(float("1.5") < 2)`, nil, 1},
		{`println(2 == float("2"))`, nil, 1},
		{`println(float("0") == 0)`, nil, 1},
		{`println(int(3.14))`, nil, 3},
		{`println(int(-2.5))`, nil, -2},
		{`println(int(1.5 + 2.5))`, nil, 4},
		{`println(2 == 2.0)`, nil, 1},
		{`println(1.5 < 2)`, nil, 1},
		{`println(rand() >= 0)`, nil, 1},
		{`println(rand() % 1)`, nil, 0},
		{`n = rand() % 50; if n>=0 { if n<50 { println(1) } else { println(0) } } else { println(0) }`, nil, 1},
		{"println(1<<4)", nil, 16},
		{"println(1<<0)", nil, 1},
		{"println(256>>3)", nil, 32},
		{"println(-8>>1)", nil, -4},
		{"println(1+2<<3)", nil, 24},
		{"println(1<<2+3)", nil, 32},
		{"println(4<<1==8)", nil, 1},
		{"println(8>>1<5)", nil, 1},
		{"x=3; println(x<<2)", nil, 12},
		{"x=5; println(-x)", nil, -5},
		{"x=5; println(--x)", nil, 5},
		{"x=3; println(-(x+2))", nil, -5},
		{"println(1<<64)", nil, 0},
		{"println(-8>>64)", nil, -1},
		{"println(8>>64)", nil, 0},
		{"println(1 && 1)", nil, 1},
		{"println(1 && 0)", nil, 0},
		{"println(0 || 1)", nil, 1},
		{"println(0 || 0)", nil, 0},
		{"println(!0)", nil, 1},
		{"println(!5)", nil, 0},
		{"println(!0.0)", nil, 1},
		{"println(!-0.0)", nil, 1},
		{"println(!1.5)", nil, 0},
		{`println(!"")`, nil, 1},
		{`println(!"a")`, nil, 0},
		{"println(0 && (1/0))", nil, 0},
		{"println(1 || (1/0))", nil, 1},
		{"println(1 || 0 && 0)", nil, 1},
		{"x=10; x+=5; x-=3; x*=2; x/=4; x%=4; println(x)", nil, 2},
		{"x=1; x<<=4; x>>=2; println(x)", nil, 4},
		{"i=0; s=0; while i<5 { i+=1; if i==3 { continue }; s+=i }; println(s)", nil, 12},
		{"s=0; for i=1; i<=5; i+=1 { s+=i }; println(s)", nil, 15},
		{"s=0; for i=1; i<=6; i+=1 { if i%2==0 { continue }; s+=i }; println(s)", nil, 9},
		{"i=0; s=0; for ; i<4; i+=1 { s+=i }; println(s)", nil, 6},
		{"i=0; for i<5 { i+=1 }; println(i)", nil, 5},
		{"i=0; for { i+=1; if i==4 { break } }; println(i)", nil, 4},
		{"println(0xff)", nil, 255},
		{"println(0b1010_0101)", nil, 165},
		{"println(0o755)", nil, 493},
		{"println('A')", nil, 65},
		{`println('\n')`, nil, 10},
		{"println(0xff & 0x0f)", nil, 15},
		{"println(0x0f | 0xf0)", nil, 255},
		{"println(0xff ^ 0x0f)", nil, 240},
		{"println(~0)", nil, -1},
		{"x=5; println(~x)", nil, -6},
		{"println(1 << 3 | 1 << 1)", nil, 10},
		{"x=0x0f; x|=0xf0; x&=0x3c; x^=0x0c; println(x)", nil, 0x30},
		{"println(abs(-42))", nil, 42},
		{"println(min(10, 3))", nil, 3},
		{"println(max(10, 3))", nil, 10},
		{"println(int(sqrt(16)))", nil, 4},
		{"println(floor(-3.2))", nil, -4},
		{"println(ceil(3.2))", nil, 4},
	}

	tmpDir := t.TempDir()

	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			compiler := NewCompiler(tt.expr)
			compiler.Lex()

			var buf bytes.Buffer
			if err := compiler.Compile(&buf); err != nil {
				t.Fatalf("Compile failed: %v", err)
			}

			asmFile := filepath.Join(tmpDir, "test.s")
			objFile := filepath.Join(tmpDir, "test.o")
			exeFile := filepath.Join(tmpDir, "test")
			if runtime.GOOS == "windows" {
				exeFile += ".exe"
			}

			defer func() {
				os.Remove(asmFile)
				os.Remove(objFile)
				os.Remove(exeFile)
			}()

			if err := os.WriteFile(asmFile, buf.Bytes(), 0644); err != nil {
				t.Fatalf("WriteFile failed: %v", err)
			}

			asCmd := exec.Command("as", "-64", asmFile, "-o", objFile)
			if out, err := asCmd.CombinedOutput(); err != nil {
				t.Fatalf("as failed: %v\n%s", err, out)
			}

			var ldCmd *exec.Cmd
			if runtime.GOOS == "windows" {
				ldCmd = exec.Command("ld", objFile, "-o", exeFile, "-lkernel32", "-lshell32", "-ladvapi32")
			} else {
				ldCmd = exec.Command("ld", objFile, "-o", exeFile)
			}
			if out, err := ldCmd.CombinedOutput(); err != nil {
				t.Fatalf("ld failed: %v\n%s", err, out)
			}

			runCmd := exec.Command(exeFile, tt.args...)
			out, err := runCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("execution failed: %v\n%s", err, out)
			}

			result := strings.TrimSpace(string(out))
			got, err := strconv.Atoi(result)
			if err != nil {
				t.Fatalf("failed to parse output %q: %v", result, err)
			}

			if got != tt.want {
				t.Errorf("Compile(%q) = %d, want %d", tt.expr, got, tt.want)
			}
		})
	}
}

func TestCompileString(t *testing.T) {
	tests := []struct {
		expr string
		want string
	}{
		{`x = "Fizz"; println(x)`, "Fizz\n"},
		{`x = "Fizz"; y = "Buzz"; print(x); println(y)`, "FizzBuzz\n"},
		{`x = "abc"; println(x); println(123)`, "abc\n123\n"},
		{`x = "Fizz"; y = x; println(y)`, "Fizz\n"},
		{`println(str(42))`, "42\n"},
		{`println(str(-7))`, "-7\n"},
		{`println(str(0))`, "0\n"},
		{`x = str(123); println(x)`, "123\n"},
		{`x = str(7 * 6); println(x)`, "42\n"},
		{`println(float("3.14"))`, "3.14000000000000012\n"},
		{`println(float("-2.5"))`, "-2.5\n"},
		{`println(float("0"))`, "0.0\n"},
		{`println(float("42"))`, "42.0\n"},
		{`println(float(".5"))`, "0.5\n"},
		{`println(float("100.001"))`, "100.00100000000000477\n"},
		{`println(float("-0.0001"))`, "-0.0001\n"},
		{`println(float("4.9999999"))`, "4.99999990000000064\n"},
		{`x = float("1.25"); println(x)`, "1.25\n"},
		{`print(float("1.5")); println(float("2.5"))`, "1.52.5\n"},
		{`println(str(float("3.14")))`, "3.14000000000000012\n"},
		{`println(str(float("-2.5")))`, "-2.5\n"},
		{`println(float(7))`, "7.0\n"},
		{`println(float(-3))`, "-3.0\n"},
		{`x = "abc"; println(str(x))`, "abc\n"},
		{`x = float("3.14"); println(str(x))`, "3.14000000000000012\n"},
		{`println(float("1.2") + 1)`, "2.20000000000000016\n"},
		{`println(1 + float("2.5"))`, "3.5\n"},
		{`println(float("10") / 4)`, "2.5\n"},
		{`println(float("3") * float("0.5"))`, "1.5\n"},
		{`println(3.14)`, "3.14000000000000012\n"},
		{`println(-2.5)`, "-2.5\n"},
		{`println(0.0)`, "0.0\n"},
		{`println(1.5 + 2.5)`, "4.0\n"},
		{`println(2.0 * 3.0)`, "6.0\n"},
		{`println(10.0 / 4.0)`, "2.5\n"},
		{`println(str(3.14))`, "3.14000000000000012\n"},
		{`x = 1.25; println(x)`, "1.25\n"},
		{`x = 1.5; println(-x)`, "-1.5\n"},
		{`println()`, "\n"},
		{`println("a", 1, 2.5)`, "a 1 2.5\n"},
		{`print("x=", 10); println()`, "x=10\n"},
		{`println(abs(-2.5))`, "2.5\n"},
		{`println(sqrt(2.25))`, "1.5\n"},
		{`println(min(1.5, 2), max(1, 2.5))`, "1.5 2.5\n"},
		{`println("foo" + "bar")`, "foobar\n"},
		{`s = "hi"; s += " " + "mame"; println(s)`, "hi mame\n"},
		{`println(substr("abcdef", 1, 4))`, "bcde\n"},
		{`println(substr("abcdef", 3))`, "def\n"},
		{`println(chr(65) + chr(66) + chr('あ'))`, "ABあ\n"},
	}

	tmpDir := t.TempDir()

	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			compiler := NewCompiler(tt.expr)
			compiler.Lex()

			var buf bytes.Buffer
			if err := compiler.Compile(&buf); err != nil {
				t.Fatalf("Compile failed: %v", err)
			}

			asmFile := filepath.Join(tmpDir, "test.s")
			objFile := filepath.Join(tmpDir, "test.o")
			exeFile := filepath.Join(tmpDir, "test")
			if runtime.GOOS == "windows" {
				exeFile += ".exe"
			}

			defer func() {
				os.Remove(asmFile)
				os.Remove(objFile)
				os.Remove(exeFile)
			}()

			if err := os.WriteFile(asmFile, buf.Bytes(), 0644); err != nil {
				t.Fatalf("WriteFile failed: %v", err)
			}

			asCmd := exec.Command("as", "-64", asmFile, "-o", objFile)
			if out, err := asCmd.CombinedOutput(); err != nil {
				t.Fatalf("as failed: %v\n%s", err, out)
			}

			var ldCmd *exec.Cmd
			if runtime.GOOS == "windows" {
				ldCmd = exec.Command("ld", objFile, "-o", exeFile, "-lkernel32", "-lshell32", "-ladvapi32")
			} else {
				ldCmd = exec.Command("ld", objFile, "-o", exeFile)
			}
			if out, err := ldCmd.CombinedOutput(); err != nil {
				t.Fatalf("ld failed: %v\n%s", err, out)
			}

			runCmd := exec.Command(exeFile)
			out, err := runCmd.CombinedOutput()
			if err != nil {
				t.Fatalf("execution failed: %v\n%s", err, out)
			}

			if string(out) != tt.want {
				t.Errorf("Compile(%q) = %q, want %q", tt.expr, string(out), tt.want)
			}
		})
	}
}

func TestEvalPanic(t *testing.T) {
	tests := []struct {
		expr string
		want string
	}{
		{"1/0", "division by zero"},
		{"1%0", "division by zero"},
		{"x=0; 5/x", "division by zero"},
		{"x=0; 5%x", "division by zero"},
		{`panic("boom")`, "boom"},
		{`if 1==1 { panic("nope") } else { 0 }`, "nope"},
		{"break", "break outside of loop"},
		{"if 1==1 { break }", "break outside of loop"},
		{"continue", "continue outside of loop"},
		{"if 1==1 { continue }", "continue outside of loop"},
		{`float("")`, "invalid syntax"},
		{`float("abc")`, "invalid syntax"},
		{`float("3abc")`, "invalid syntax"},
		{`float(".")`, "invalid syntax"},
		{`float("   ")`, "invalid syntax"},
		{`1 + "x"`, "invalid operand types"},
		{`"x" + 1`, "invalid operand types"},
		{`"a" - "b"`, "invalid operand types"},
		{`byte("abc", 3)`, "index out of range"},
		{`byte("abc", -1)`, "index out of range"},
		{`float("1.5") % 2`, "invalid operand types"},
		{`2 % float("1.5")`, "invalid operand types"},
		{`1.5 << 1`, "invalid operand types"},
		{`1 << 1.5`, "invalid operand types"},
		{`"a" << 1`, "invalid operand types"},
		{`1 << -1`, "negative shift amount"},
		{`1 >> -1`, "negative shift amount"},
		{`x = "a"; -x`, "invalid operand types"},
		{`len(123)`, "len() expects a string"},
		{`panic(123)`, "panic() expects a string"},
		{`arg("1")`, "invalid operand types"},
		{`1.5 & 1`, "invalid operand types"},
		{`1 | "a"`, "invalid operand types"},
		{`x = 1.5; ~x`, "invalid operand types"},
		{`sqrt(-1)`, "sqrt of negative number"},
		{`abs("a")`, "invalid operand types"},
		{`min("a", 1)`, "invalid operand types"},
		{`floor("a")`, "invalid operand types"},
	}
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			defer func() {
				r := recover()
				if r == nil {
					t.Fatalf("Eval(%q) did not panic", tt.expr)
				}
				if msg, ok := r.(string); !ok || !strings.Contains(msg, tt.want) {
					t.Errorf("Eval(%q) panic = %v, want %q", tt.expr, r, tt.want)
				}
			}()
			c := NewCompiler(tt.expr)
			c.Lex()
			c.Eval()
		})
	}
}

func TestCompilePanic(t *testing.T) {
	tests := []struct {
		expr string
		want string
	}{
		{"println(1/0)", "division by zero"},
		{"println(1%0)", "division by zero"},
		{"x=0; println(5/x)", "division by zero"},
		{`panic("boom")`, "boom"},
		{`if 1==1 { panic("kaboom") } else { println(0) }`, "kaboom"},
		{`x = float(""); println(0)`, "invalid float syntax"},
		{`x = float("abc"); println(0)`, "invalid float syntax"},
		{`x = float("3abc"); println(0)`, "invalid float syntax"},
		{`x = float("."); println(0)`, "invalid float syntax"},
		{`println(1 + "x")`, "invalid operand types"},
		{`println(float("1.5") % 2)`, "invalid operand types"},
		{`println("a" - "b")`, "invalid operand types"},
		{`println(byte("abc", 3))`, "index out of range"},
		{`println(byte("abc", -1))`, "index out of range"},
		{`println(1.5 << 1)`, "invalid operand types"},
		{`println(1 >> 1.5)`, "invalid operand types"},
		{`println(1 << -1)`, "negative shift amount"},
		{`println(1 >> -1)`, "negative shift amount"},
		{`x = "a"; println(-x)`, "invalid operand types"},
		{`println(len(123))`, "invalid operand types"},
		{`panic(123)`, "invalid operand types"},
		{`println(arg("1"))`, "invalid operand types"},
		{`a = [1, 2]; println(a[2])`, "index out of range"},
		{`a = [1, 2]; println(a[-1])`, "index out of range"},
		{`a = []; println(pop(a))`, "index out of range"},
		{`a = [1]; println(a + 1)`, "invalid operand types"},
		{`a = [1]; println(-a)`, "invalid operand types"},
		{`println(1.5 & 1)`, "invalid operand types"},
		{`println(1 | "a")`, "invalid operand types"},
		{`x = 1.5; println(~x)`, "invalid operand types"},
		{`println(sqrt(-1))`, "sqrt of negative number"},
		{`println(abs("a"))`, "invalid operand types"},
		{`println(min("a", 1))`, "invalid operand types"},
		{`println(floor("a"))`, "invalid operand types"},
	}
	tmpDir := t.TempDir()
	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			expr := tt.expr
			compiler := NewCompiler(expr)
			compiler.Lex()
			var buf bytes.Buffer
			if err := compiler.Compile(&buf); err != nil {
				t.Fatalf("Compile failed: %v", err)
			}
			asmFile := filepath.Join(tmpDir, "test.s")
			objFile := filepath.Join(tmpDir, "test.o")
			exeFile := filepath.Join(tmpDir, "test")
			if runtime.GOOS == "windows" {
				exeFile += ".exe"
			}
			defer func() {
				os.Remove(asmFile)
				os.Remove(objFile)
				os.Remove(exeFile)
			}()
			if err := os.WriteFile(asmFile, buf.Bytes(), 0644); err != nil {
				t.Fatalf("WriteFile failed: %v", err)
			}
			asCmd := exec.Command("as", "-64", asmFile, "-o", objFile)
			if out, err := asCmd.CombinedOutput(); err != nil {
				t.Fatalf("as failed: %v\n%s", err, out)
			}
			var ldCmd *exec.Cmd
			if runtime.GOOS == "windows" {
				ldCmd = exec.Command("ld", objFile, "-o", exeFile, "-lkernel32", "-lshell32", "-ladvapi32")
			} else {
				ldCmd = exec.Command("ld", objFile, "-o", exeFile)
			}
			if out, err := ldCmd.CombinedOutput(); err != nil {
				t.Fatalf("ld failed: %v\n%s", err, out)
			}
			runCmd := exec.Command(exeFile)
			var stdout, stderr bytes.Buffer
			runCmd.Stdout = &stdout
			runCmd.Stderr = &stderr
			err := runCmd.Run()
			exitErr, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("expected non-zero exit, got err=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
			}
			if exitErr.ExitCode() != 1 {
				t.Errorf("exit code = %d, want 1", exitErr.ExitCode())
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr = %q, want it to contain %q", stderr.String(), tt.want)
			}
		})
	}
}

func compileAndRun(t *testing.T, tmpDir, src string, args ...string) (string, string, error) {
	t.Helper()
	compiler := NewCompiler(src)
	compiler.Lex()
	var buf bytes.Buffer
	if err := compiler.Compile(&buf); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	asmFile := filepath.Join(tmpDir, "prog.s")
	objFile := filepath.Join(tmpDir, "prog.o")
	exeFile := filepath.Join(tmpDir, "prog")
	if runtime.GOOS == "windows" {
		exeFile += ".exe"
	}
	defer func() {
		os.Remove(asmFile)
		os.Remove(objFile)
		os.Remove(exeFile)
	}()
	if err := os.WriteFile(asmFile, buf.Bytes(), 0644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	if out, err := exec.Command("as", "-64", asmFile, "-o", objFile).CombinedOutput(); err != nil {
		t.Fatalf("as failed: %v\n%s", err, out)
	}
	ldArgs := []string{objFile, "-o", exeFile}
	if runtime.GOOS == "windows" {
		ldArgs = append(ldArgs, "-lkernel32", "-lshell32", "-ladvapi32")
	}
	if out, err := exec.Command("ld", ldArgs...).CombinedOutput(); err != nil {
		t.Fatalf("ld failed: %v\n%s", err, out)
	}
	cmd := exec.Command(exeFile, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestEvalCompileMatch(t *testing.T) {
	tests := []struct {
		name string
		src  string
		args []string
	}{
		{"arith_and_unary", `x = 7; y = 2.5; println(-x); println(--x); println(-(x + 3)); println(-y); println(-y + x)`, nil},
		{"shifts", `println(1 << 4); println(256 >> 3); println(-8 >> 1); println(1 << 64); println(-8 >> 64); println(8 >> 64)`, nil},
		{"control_flow", `i = 0; s = 0; while i < 10 { i = i + 1; if i == 6 { break }; s = s + i }; println(s)`, nil},
		{"types_and_conv", `a = str(42); b = str(-3.5); println(a); println(b); println(len(a)); println(int(a) + 1); println(float(b) * 2)`, nil},
		{"args", `println(narg()); i = 1; while i <= narg() { print(arg(i)); print(":"); println(len(arg(i))); i = i + 1 }`, []string{"hello", "123", "ほげ"}},
		{"logic_for_continue", `s = 0; for i = 0; i < 10; i += 1 { if i % 2 == 0 || i == 7 { continue }; if i > 0 && i < 9 { s += i } }; println(s); println(!0); println(!0.0); println(!"")`, nil},
		{"bitwise_literals", `a = 0b1100_1010; b = 0x0f; println(a & b); println(a | b); println(a ^ b); println(~a); println('Z' - 'A' + 1)`, nil},
		{"multiarg_and_math", `println(); println("res:", abs(-7), abs(-2.5), min(3, 5), max(1.5, 2), sqrt(9), floor(-3.2), ceil(3.2)); print("a", 1, "b"); println()`, nil},
		{"strings", `a = "hello"; b = a + " " + "world"; println(b, len(b), b == "hello world", "abc" < "abd", "ab" < "abc"); println(substr(b, 6, 5), substr(b, 6), index(b, "wor"), index(b, "zzz")); println(byte(a, 0), chr(65) + chr('あ'))`, nil},
		{"user_funcs_and_recursion", `
G = 100
func add(a, b) {
  return a + b
}
func fib(n) {
  if n <= 1 { return n }
  return fib(n - 1) + fib(n - 2)
}
func is_even(n) {
  if n == 0 { return 1 }
  return is_odd(n - 1)
}
func is_odd(n) {
  if n == 0 { return 0 }
  return is_even(n - 1)
}
func local_shadow(n) {
  i = 0
  s = 0
  for i = 1; i <= n; i += 1 {
    s += i
  }
  return s + G
}
func greet(name) {
  return "hi, " + name + "!"
}
func noop() {
  x = 1
}
func early() {
  return
  return 99
}
func read_arg1() {
  return arg(1)
}
i = 42
println(add(3, 4), add(1.5, 2.5))
println(fib(10))
println(is_even(10), is_odd(10), is_odd(7))
println(local_shadow(5), i)
println(greet("mame"))
println(noop(), early())
println(read_arg1(), narg())
`, []string{"from_arg"}},
		{"arrays_and_mutation", `
func append_range(arr, n) {
  for i = 0; i < n; i += 1 {
    push(arr, i * i)
  }
}
func sort(a) {
  n = len(a)
  for i = 0; i < n; i += 1 {
    for j = 0; j < n - 1 - i; j += 1 {
      if a[j] > a[j + 1] {
        t = a[j]
        a[j] = a[j + 1]
        a[j + 1] = t
      }
    }
  }
}
a = []
append_range(a, 10)
println(a, len(a), pop(a), len(a))
b = [5, 1, 4, 2, 3]
sort(b)
b[0] += 100
println(b)
m = [[1, "two"], [3.5, array(2)]]
m[1][1][0] = 42
println(m)
`, nil},
	}

	tmpDir := t.TempDir()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var evalOut bytes.Buffer
			ec := NewCompiler(tt.src)
			ec.out = &evalOut
			ec.Lex()
			ec.Eval(tt.args...)

			compOut, compErr, err := compileAndRun(t, tmpDir, tt.src, tt.args...)
			if err != nil {
				t.Fatalf("compileAndRun failed: %v\nstderr=%s", err, compErr)
			}
			if evalOut.String() != compOut {
				t.Errorf("eval/compile mismatch:\neval:    %q\ncompile: %q", evalOut.String(), compOut)
			}
		})
	}

	// Cross-check deterministic example programs.
	examples := []struct {
		file string
		args []string
	}{
		{"examples/fizzbuzz.mame", []string{"20"}},
		{"examples/fib.mame", []string{"10"}},
		{"examples/gcd.mame", []string{"48", "18"}},
		{"examples/factorial.mame", []string{"10"}},
		{"examples/mandelbrot_float.mame", nil},
		{"examples/quicksort.mame", nil},
		{"examples/sieve.mame", []string{"50"}},
		{"examples/life.mame", []string{"3"}},
		{"examples/caesar.mame", []string{"Hello, Mame!", "13"}},
		{"examples/bitops.mame", nil},
		{"examples/wc.mame", []string{"README.md"}},
		{"examples/fern_array.mame", nil},
	}
	for _, ex := range examples {
		t.Run(ex.file, func(t *testing.T) {
			b, err := os.ReadFile(ex.file)
			if err != nil {
				t.Fatalf("ReadFile(%s): %v", ex.file, err)
			}
			src := string(b)

			var evalOut bytes.Buffer
			ec := NewCompiler(src)
			ec.out = &evalOut
			ec.Lex()
			ec.Eval(ex.args...)

			compOut, compErr, err := compileAndRun(t, tmpDir, src, ex.args...)
			if err != nil {
				t.Fatalf("compileAndRun(%s) failed: %v\nstderr=%s", ex.file, err, compErr)
			}
			if evalOut.String() != compOut {
				t.Errorf("%s eval/compile mismatch:\neval:\n%s\ncompile:\n%s", ex.file, evalOut.String(), compOut)
			}
		})
	}
}

func TestErrorLineCol(t *testing.T) {
	t.Run("lex_errors", func(t *testing.T) {
		tests := []struct {
			src  string
			want string
		}{
			{"x = 1\ny = @", "2:5: unknown char: @"},
			{"x = 1\n\"unterminated", "2:1: unterminated string"},
			{"a = 1\n  0x", "2:3: invalid hex literal"},
			{"'ab'", "1:1: unterminated char literal"},
		}
		for _, tt := range tests {
			c := NewCompiler(tt.src)
			err := c.LexErr()
			if err == nil {
				t.Fatalf("LexErr(%q) = nil, want %q", tt.src, tt.want)
			}
			if err.Error() != tt.want {
				t.Errorf("LexErr(%q) = %q, want %q", tt.src, err.Error(), tt.want)
			}
		}
	})

	t.Run("parse_and_compile_errors", func(t *testing.T) {
		tests := []struct {
			src  string
			want string
		}{
			{"x = (1 + 2\ny = 3", "1:11: expected TOK_RPAREN, got TOK_SEMI"},
			{"x = 1\n  break", "2:3: break outside of loop"},
			{"x = 1\n  continue", "2:3: continue outside of loop"},
			{"x = 1\n  foo(1)", "2:3: unknown function: foo"},
			{"return 1", "1:1: return outside of function"},
			{"func f(a, b) { return a + b }\nf(1)", "2:1: f takes 2 args, got 1"},
			{"func println(x) { return x }", "1:6: cannot redefine builtin function: println"},
			{"func f() {}\nfunc f() {}", "2:6: duplicate function declaration: f"},
		}
		for _, tt := range tests {
			c := NewCompiler(tt.src)
			if err := c.LexErr(); err != nil {
				t.Fatalf("LexErr(%q) unexpected: %v", tt.src, err)
			}
			var buf bytes.Buffer
			err := c.Compile(&buf)
			if err == nil {
				t.Fatalf("Compile(%q) = nil, want %q", tt.src, tt.want)
			}
			if err.Error() != tt.want {
				t.Errorf("Compile(%q) = %q, want %q", tt.src, err.Error(), tt.want)
			}

			c2 := NewCompiler(tt.src)
			if err := c2.LexErr(); err != nil {
				t.Fatalf("LexErr(%q) unexpected: %v", tt.src, err)
			}
			_, err = c2.EvalErr()
			if err == nil {
				t.Fatalf("EvalErr(%q) = nil, want %q", tt.src, tt.want)
			}
			if err.Error() != tt.want {
				t.Errorf("EvalErr(%q) = %q, want %q", tt.src, err.Error(), tt.want)
			}
		}
	})
}

func TestReadlineAndFileIO(t *testing.T) {
	tmpDir := t.TempDir()

	t.Run("readline", func(t *testing.T) {
		src := `a = readline(); b = readline(); c = readline(); println(a, "|", b, "|", len(c))`
		stdinData := "hello\r\nworld\n"

		var evalOut bytes.Buffer
		ec := NewCompiler(src)
		ec.in = strings.NewReader(stdinData)
		ec.out = &evalOut
		ec.Lex()
		ec.Eval()

		// Compile and run with stdin
		cc := NewCompiler(src)
		cc.Lex()
		var asm bytes.Buffer
		if err := cc.Compile(&asm); err != nil {
			t.Fatalf("Compile failed: %v", err)
		}
		asmFile := filepath.Join(tmpDir, "rl.s")
		objFile := filepath.Join(tmpDir, "rl.o")
		exeFile := filepath.Join(tmpDir, "rl")
		if runtime.GOOS == "windows" {
			exeFile += ".exe"
		}
		if err := os.WriteFile(asmFile, asm.Bytes(), 0644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("as", "-64", asmFile, "-o", objFile).CombinedOutput(); err != nil {
			t.Fatalf("as: %v\n%s", err, out)
		}
		ldArgs := []string{objFile, "-o", exeFile}
		if runtime.GOOS == "windows" {
			ldArgs = append(ldArgs, "-lkernel32", "-lshell32", "-ladvapi32")
		}
		if out, err := exec.Command("ld", ldArgs...).CombinedOutput(); err != nil {
			t.Fatalf("ld: %v\n%s", err, out)
		}
		cmd := exec.Command(exeFile)
		cmd.Stdin = strings.NewReader(stdinData)
		var compOut, compErr bytes.Buffer
		cmd.Stdout = &compOut
		cmd.Stderr = &compErr
		if err := cmd.Run(); err != nil {
			t.Fatalf("run: %v\nstderr=%s", err, compErr.String())
		}

		want := "hello | world | 0\n"
		if evalOut.String() != want {
			t.Errorf("eval readline = %q, want %q", evalOut.String(), want)
		}
		if compOut.String() != want {
			t.Errorf("compile readline = %q, want %q", compOut.String(), want)
		}
	})

	t.Run("read_write_file", func(t *testing.T) {
		p := filepath.Join(tmpDir, "sample.txt")
		src := `n = write_file(arg(1), "hello\nmame!"); s = read_file(arg(1)); println(n, len(s), s == "hello\nmame!")`

		var evalOut bytes.Buffer
		ec := NewCompiler(src)
		ec.out = &evalOut
		ec.Lex()
		ec.Eval(p)

		p2 := filepath.Join(tmpDir, "sample2.txt")
		compOut, compErr, err := compileAndRun(t, tmpDir, src, p2)
		if err != nil {
			t.Fatalf("compileAndRun failed: %v\nstderr=%s", err, compErr)
		}
		want := "11 11 1\n"
		if evalOut.String() != want {
			t.Errorf("eval file io = %q, want %q", evalOut.String(), want)
		}
		if compOut != want {
			t.Errorf("compile file io = %q, want %q", compOut, want)
		}
	})

	t.Run("read_missing_file_error", func(t *testing.T) {
		missing := filepath.Join(tmpDir, "does_not_exist.txt")
		src := `println(read_file(arg(1)))`

		ec := NewCompiler(src)
		ec.Lex()
		if _, err := ec.EvalErr(missing); err == nil || !strings.Contains(err.Error(), "io error") {
			t.Errorf("EvalErr missing file = %v, want io error", err)
		}

		_, compErr, err := compileAndRun(t, tmpDir, src, missing)
		if err == nil || !strings.Contains(compErr, "io error") {
			t.Errorf("compile missing file: err=%v stderr=%q, want io error", err, compErr)
		}
	})
}

func TestOptimizeCodegen(t *testing.T) {
	t.Run("constant_folding", func(t *testing.T) {
		c := NewCompiler(`println(2 + 3 * 4)`)
		c.Lex()
		var buf bytes.Buffer
		if err := c.Compile(&buf); err != nil {
			t.Fatal(err)
		}
		asm := buf.String()
		if !strings.Contains(asm, "movq $14, %rax") {
			t.Errorf("expected constant folding to 14, got:\n%s", asm)
		}
		if strings.Contains(asm, ".Lbin_promote_") {
			t.Errorf("expected no runtime tag dispatch for constant expr")
		}
	})

	t.Run("static_int_loop_elides_tag_dispatch", func(t *testing.T) {
		c := NewCompiler(`s = 0; for i = 0; i < 10; i += 1 { s += i }; println(s)`)
		c.Lex()
		var buf bytes.Buffer
		if err := c.Compile(&buf); err != nil {
			t.Fatal(err)
		}
		asm := buf.String()
		if strings.Contains(asm, ".Lbin_promote_") {
			t.Errorf("expected tag dispatch elimination in pure int loop, got:\n%s", asm)
		}
	})

	t.Run("dead_branch_eliminated", func(t *testing.T) {
		c := NewCompiler(`if 0 { println("dead") } else { println("live") }`)
		c.Lex()
		var buf bytes.Buffer
		if err := c.Compile(&buf); err != nil {
			t.Fatal(err)
		}
		asm := buf.String()
		if strings.Contains(asm, `"dead"`) {
			t.Errorf("expected dead branch string to be eliminated")
		}
		if !strings.Contains(asm, `"live"`) {
			t.Errorf("expected live branch string to remain")
		}
	})

	t.Run("dynamic_var_keeps_soundness", func(t *testing.T) {
		tmpDir := t.TempDir()
		// Variable conditionally reassigned to float or read before float assignment must still work.
		src := `
x = 1
if narg() == 0 { x = 2.5 }
println(x + 1)
println(y + 1)
y = 3.5
println(y + 1)
`
		var evalOut bytes.Buffer
		ec := NewCompiler(src)
		ec.out = &evalOut
		ec.Lex()
		ec.Eval()

		compOut, compErr, err := compileAndRun(t, tmpDir, src)
		if err != nil {
			t.Fatalf("compileAndRun: %v\nstderr=%s", err, compErr)
		}
		if evalOut.String() != compOut {
			t.Errorf("mismatch:\neval:    %q\ncompile: %q", evalOut.String(), compOut)
		}
	})
}

func TestHeapGrowthAndReuse(t *testing.T) {
	tmpDir := t.TempDir()
	// Allocate well past the 1 MiB initial BSS heap via both string doubling
	// and dynamic array growth (which also exercises freelist reuse).
	src := `
sentinel = 987654321
s = "0123456789abcdef"
for i = 0; i < 17; i += 1 {
  s = s + s
}
a = []
for i = 0; i < 100000; i += 1 {
  push(a, i)
}
println(len(s), len(a), a[0], a[99999], sentinel)
`
	compOut, compErr, err := compileAndRun(t, tmpDir, src)
	if err != nil {
		t.Fatalf("compileAndRun failed: %v\nstderr=%s", err, compErr)
	}
	want := "2097152 100000 0 99999 987654321\n"
	if compOut != want {
		t.Errorf("heap growth output = %q, want %q", compOut, want)
	}
}

func TestTargetCodegen(t *testing.T) {
	src := `
func f(x) { return x + 1 }
a = [f(1), rand()]
s = readline()
write_file("out.txt", read_file("in.txt") + s)
println(a, arg(1), narg())
`
	targets := []struct {
		goos string
		want []string
	}{
		{"linux", []string{".globl _start", "movq $60, %rax", "SYS_getrandom", "SYS_mmap", "SYS_open"}},
		{"windows", []string{".globl main", "call ExitProcess", "call SystemFunction036", "call VirtualAlloc", "call CreateFileA"}},
		{"darwin", []string{".globl _main", "call _exit", "call _arc4random_buf", "call _mmap", "call _open", "0x601"}},
	}
	for _, tt := range targets {
		t.Run(tt.goos, func(t *testing.T) {
			c := NewCompiler(src)
			if err := c.LexErr(); err != nil {
				t.Fatalf("LexErr: %v", err)
			}
			c.SetTargetOS(tt.goos)
			var buf bytes.Buffer
			if err := c.Compile(&buf); err != nil {
				t.Fatalf("Compile(%s) failed: %v", tt.goos, err)
			}
			asm := buf.String()
			for _, w := range tt.want {
				if !strings.Contains(asm, w) {
					t.Errorf("target %s assembly missing %q", tt.goos, w)
				}
			}
		})
	}
}
