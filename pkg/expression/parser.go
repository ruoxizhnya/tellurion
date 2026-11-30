package expression

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Parser parses factor expression DSL strings into AST
type Parser struct {
	tokens []token
	pos    int
}

// token represents a lexical token
type token struct {
	typ tokenType
	val string
}

type tokenType int

const (
	tokenEOF tokenType = iota
	tokenNumber
	tokenIdentifier
	tokenLParen
	tokenRParen
	tokenComma
	tokenPlus
	tokenMinus
	tokenMul
	tokenDiv
	tokenPow
	tokenGT
	tokenLT
	tokenEQ
	tokenGE
	tokenLE
	tokenAND
	tokenOR
	tokenNOT
	// Add more operators as needed
)

// NewParser creates a new expression parser
func NewParser() *Parser {
	return &Parser{}
}

// Parse parses a factor expression string into an AST
func (p *Parser) Parse(formula string) (*Expression, error) {
	if strings.TrimSpace(formula) == "" {
		return nil, fmt.Errorf("empty formula")
	}

	tokens, err := tokenize(formula)
	if err != nil {
		return nil, fmt.Errorf("tokenization failed: %w", err)
	}

	p.tokens = tokens
	p.pos = 0

	ast, err := p.parseExpression()
	if err != nil {
		return nil, fmt.Errorf("parse failed: %w", err)
	}

	if !p.isAtEnd() {
		return nil, fmt.Errorf("unexpected token: %s", p.current().val)
	}

	expr := &Expression{
		Formula: formula,
		AST:     ast,
		Inputs:  ExtractInputs(ast),
	}

	return expr, nil
}

// reservedConstructs 是 DSL 的**非图灵白名单**（I-V09.P1）：这些词一旦作为
// 标识符出现，说明书写者在试图表达循环 / 分支语句 / 函数定义（递归）/
// 模块导入 / 动态求值 / IO / 并发等**非表达式**构造。DSL 只允许「数据字段、
// 字面量、已登记算子、算术/比较/逻辑」，故在**词法阶段**直接拒绝：
//   - 报错点贴近真实意图（`for(...)` 不该被当成「未知算子」）；
//   - 不会因为将来注册了同名算子/字段而悄悄放行（白名单是语法层的硬边界）。
//
// 白名单原则：只收**不可能成为数据字段或算子**的词。`open`（行情字段）、
// `and/or/not`（逻辑关键字，走上面的分支）都不进表。
var reservedConstructs = map[string]string{
	// 循环 / 分支 / 控制流
	"for": "循环语句", "foreach": "循环语句", "while": "循环语句", "loop": "循环语句",
	"do": "循环语句", "until": "循环语句", "repeat": "循环语句",
	"if": "分支语句", "then": "分支语句", "else": "分支语句", "elif": "分支语句",
	"switch": "分支语句", "case": "分支语句", "default": "分支语句",
	"break": "控制流", "continue": "控制流", "goto": "控制流", "return": "控制流",
	"yield": "控制流", "throw": "控制流", "try": "控制流", "catch": "控制流",
	"finally": "控制流", "defer": "控制流", "panic": "控制流", "recover": "控制流",
	// 函数定义（用户函数是递归的载体）
	"function": "函数定义/递归", "func": "函数定义/递归", "def": "函数定义/递归",
	"lambda": "函数定义/递归", "fn": "函数定义/递归",
	// 变量绑定 / 类型定义
	"let": "变量绑定", "var": "变量绑定", "const": "变量绑定",
	"class": "类型定义", "struct": "类型定义", "interface": "类型定义",
	// 模块导入 / 动态求值
	"import": "模块导入", "package": "模块导入", "require": "模块导入",
	"include": "模块导入", "use": "模块导入", "from": "模块导入",
	"eval": "动态求值", "exec": "动态执行", "execute": "动态执行",
	"call": "动态调用", "apply": "动态调用", "invoke": "动态调用",
	// 系统 / IO / 网络
	"system": "系统/IO", "shell": "系统/IO", "os": "系统/IO", "io": "系统/IO",
	"file": "系统/IO", "filesystem": "系统/IO", "read": "系统/IO", "write": "系统/IO",
	"print": "系统/IO", "sleep": "系统/IO", "query": "系统/IO",
	"http": "网络/IO", "socket": "网络/IO", "net": "网络/IO",
	// 并发 / 内存
	"thread": "并发", "go": "并发", "async": "并发", "await": "并发",
	"goroutine": "并发", "chan": "并发", "select": "并发",
	"new": "内存/类型", "make": "内存/类型", "delete": "内存/类型",
}

// rejectReservedConstruct 在词法阶段拦下非图灵构造；命中返回带构造类别的错误。
func rejectReservedConstruct(word string) error {
	if construct, ok := reservedConstructs[strings.ToLower(word)]; ok {
		return fmt.Errorf("非图灵 DSL：拒绝 %q（%s）；表达式只允许数据字段、字面量、已登记算子与算术/比较/逻辑",
			word, construct)
	}
	return nil
}

// tokenize converts a formula string into tokens
func tokenize(formula string) ([]token, error) {
	var tokens []token
	runes := []rune(formula)
	i := 0

	for i < len(runes) {
		r := runes[i]

		// Skip whitespace
		if unicode.IsSpace(r) {
			i++
			continue
		}

		// Number
		if unicode.IsDigit(r) || r == '.' {
			start := i
			hasDot := r == '.'
			i++
			for i < len(runes) && (unicode.IsDigit(runes[i]) || runes[i] == '.') {
				if runes[i] == '.' {
					if hasDot {
						return nil, fmt.Errorf("invalid number at position %d", i)
					}
					hasDot = true
				}
				i++
			}
			tokens = append(tokens, token{typ: tokenNumber, val: string(runes[start:i])})
			continue
		}

		// Identifier (function name or data field)
		if unicode.IsLetter(r) || r == '_' {
			start := i
			i++
			for i < len(runes) && (unicode.IsLetter(runes[i]) || unicode.IsDigit(runes[i]) || runes[i] == '_') {
				i++
			}
			word := string(runes[start:i])
			// 非图灵白名单（I-V09.P1）：循环/分支/函数定义/导入/IO 等构造在
			// 词法阶段拒绝，不进入「未知算子」的泛化报错。
			if err := rejectReservedConstruct(word); err != nil {
				return nil, err
			}
			// 逻辑关键字（OBS-07）：大小写不敏感，统一归一到大写形态。
			// 注册表里也以大写登记（AND/OR/NOT），与全小写的字段名/函数名
			// 在视觉上区分。无同名冲突（注册表无 and/or/not 字段或函数）。
			switch strings.ToUpper(word) {
			case "AND":
				tokens = append(tokens, token{typ: tokenAND, val: "AND"})
			case "OR":
				tokens = append(tokens, token{typ: tokenOR, val: "OR"})
			case "NOT":
				tokens = append(tokens, token{typ: tokenNOT, val: "NOT"})
			default:
				tokens = append(tokens, token{typ: tokenIdentifier, val: word})
			}
			continue
		}

		// Operators and punctuation
		switch r {
		case '(':
			tokens = append(tokens, token{typ: tokenLParen, val: "("})
		case ')':
			tokens = append(tokens, token{typ: tokenRParen, val: ")"})
		case ',':
			tokens = append(tokens, token{typ: tokenComma, val: ","})
		case '+':
			tokens = append(tokens, token{typ: tokenPlus, val: "+"})
		case '-':
			tokens = append(tokens, token{typ: tokenMinus, val: "-"})
		case '*':
			tokens = append(tokens, token{typ: tokenMul, val: "*"})
		case '/':
			tokens = append(tokens, token{typ: tokenDiv, val: "/"})
		case '^':
			tokens = append(tokens, token{typ: tokenPow, val: "^"})
		case '>':
			// >= 优先于 >（两字符算子必须先识别，否则 `>=` 会被拆成
			// `>` + `= `，后者在 tokenizer 里直接报 unexpected '='）。
			if i+1 < len(runes) && runes[i+1] == '=' {
				tokens = append(tokens, token{typ: tokenGE, val: ">="})
				i++
			} else {
				tokens = append(tokens, token{typ: tokenGT, val: ">"})
			}
		case '<':
			if i+1 < len(runes) && runes[i+1] == '=' {
				tokens = append(tokens, token{typ: tokenLE, val: "<="})
				i++
			} else {
				tokens = append(tokens, token{typ: tokenLT, val: "<"})
			}
		case '=':
			if i+1 < len(runes) && runes[i+1] == '=' {
				tokens = append(tokens, token{typ: tokenEQ, val: "=="})
				i++
			} else {
				return nil, fmt.Errorf("unexpected character '=' at position %d", i)
			}
		default:
			return nil, fmt.Errorf("unexpected character '%c' at position %d", r, i)
		}
		i++
	}

	tokens = append(tokens, token{typ: tokenEOF, val: ""})
	return tokens, nil
}

// parseExpression parses the top-level expression.
//
// 优先级链（低 → 高，OBS-07）：OR → AND → NOT → 比较 → 加减 → 乘除 → 幂 → 一元。
// 与主流语言一致的裁决：
//   - 比较**高于** AND/OR：`a > 1 AND b > 2` = `(a>1) AND (b>2)`（若比较低于
//     AND，`a > 1 AND b` 会先算 `1 AND b`，语义荒谬）；
//   - NOT **低于**比较、高于 AND：`NOT a > b` = `NOT(a > b)`。若 NOT 放进
//     parseUnary（最高优先级），`NOT a > b` 会变成 `(NOT a) > b` —— 把逐元素
//     取反后的序列再比较，几乎从不是书写者的本意；
//   - AND 高于 OR：`a AND b OR c` = `(a AND b) OR c`。
func (p *Parser) parseExpression() (Node, error) {
	return p.parseOr()
}

// parseOr parses logical OR (lowest precedence).
func (p *Parser) parseOr() (Node, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}

	for p.match(tokenOR) {
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &BinaryOpNode{Op: "OR", Left: left, Right: right}
	}

	return left, nil
}

// parseAnd parses logical AND.
func (p *Parser) parseAnd() (Node, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}

	for p.match(tokenAND) {
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		left = &BinaryOpNode{Op: "AND", Left: left, Right: right}
	}

	return left, nil
}

// parseNot parses logical NOT（前缀，低于比较、右结合可叠加）。
func (p *Parser) parseNot() (Node, error) {
	if p.match(tokenNOT) {
		expr, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return &UnaryOpNode{Op: "NOT", Expr: expr}, nil
	}

	return p.parseComparison()
}

// parseAdditive parses addition and subtraction
func (p *Parser) parseAdditive() (Node, error) {
	left, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}

	for p.match(tokenPlus, tokenMinus) {
		op := p.previous().val
		right, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		left = &BinaryOpNode{Op: op, Left: left, Right: right}
	}

	return left, nil
}

// parseMultiplicative parses multiplication and division
func (p *Parser) parseMultiplicative() (Node, error) {
	left, err := p.parsePower()
	if err != nil {
		return nil, err
	}

	for p.match(tokenMul, tokenDiv) {
		op := p.previous().val
		right, err := p.parsePower()
		if err != nil {
			return nil, err
		}
		left = &BinaryOpNode{Op: op, Left: left, Right: right}
	}

	return left, nil
}

// parseComparison parses comparison operators
func (p *Parser) parseComparison() (Node, error) {
	left, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}

	for p.match(tokenGT, tokenLT, tokenEQ, tokenGE, tokenLE) {
		op := p.previous().val
		right, err := p.parseAdditive()
		if err != nil {
			return nil, err
		}
		left = &BinaryOpNode{Op: op, Left: left, Right: right}
	}

	return left, nil
}

// parsePower parses exponentiation
func (p *Parser) parsePower() (Node, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}

	for p.match(tokenPow) {
		op := p.previous().val
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &BinaryOpNode{Op: op, Left: left, Right: right}
	}

	return left, nil
}

// parseUnary parses unary operators
func (p *Parser) parseUnary() (Node, error) {
	if p.match(tokenMinus) {
		expr, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &UnaryOpNode{Op: "neg", Expr: expr}, nil
	}

	return p.parsePrimary()
}

// parsePrimary parses primary expressions (literals, identifiers, function calls, parentheses)
func (p *Parser) parsePrimary() (Node, error) {
	if p.match(tokenNumber) {
		val, err := strconv.ParseFloat(p.previous().val, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid number: %s", p.previous().val)
		}
		return &LiteralNode{Value: val}, nil
	}

	if p.match(tokenIdentifier) {
		name := p.previous().val

		// Check if it's a function call
		if p.check(tokenLParen) {
			return p.parseFunctionCall(name)
		}

		// It's a data field identifier
		return &IdentifierNode{Name: name}, nil
	}

	if p.match(tokenLParen) {
		expr, err := p.parseExpression()
		if err != nil {
			return nil, err
		}
		if !p.match(tokenRParen) {
			return nil, fmt.Errorf("expected ')'")
		}
		return expr, nil
	}

	return nil, fmt.Errorf("unexpected token: %s", p.current().val)
}

// parseFunctionCall parses a function call (e.g., ts_mean(close, 20))
func (p *Parser) parseFunctionCall(name string) (Node, error) {
	if !p.match(tokenLParen) {
		return nil, fmt.Errorf("expected '(' after function name")
	}

	var args []Node
	if !p.check(tokenRParen) {
		for {
			arg, err := p.parseExpression()
			if err != nil {
				return nil, err
			}
			args = append(args, arg)

			if !p.match(tokenComma) {
				break
			}
		}
	}

	if !p.match(tokenRParen) {
		return nil, fmt.Errorf("expected ')'")
	}

	// 横截面算子：类别与参数个数一律查注册表（单一事实源）。此前这里靠
	// 硬编码一个算子名判 2 参，是「名字合法集合没有单一事实源」的一处，
	// OBS-06 收敛时一并消除。
	if IsCrossSectionalOp(name) {
		arity := OperatorArity(name)
		if len(args) != arity {
			return nil, fmt.Errorf("%s requires exactly %d argument(s), got %d", name, arity, len(args))
		}
		node := &CrossSectionalNode{Op: name, Expr: args[0]}
		if arity == 2 {
			node.Group = args[1]
		}
		return node, nil
	}

	return &FunctionNode{Name: name, Args: args}, nil
}

// Helper methods for token manipulation

func (p *Parser) match(types ...tokenType) bool {
	for _, t := range types {
		if p.check(t) {
			p.advance()
			return true
		}
	}
	return false
}

func (p *Parser) check(t tokenType) bool {
	if p.isAtEnd() {
		return false
	}
	return p.current().typ == t
}

func (p *Parser) advance() token {
	if !p.isAtEnd() {
		p.pos++
	}
	return p.previous()
}

func (p *Parser) isAtEnd() bool {
	return p.current().typ == tokenEOF
}

func (p *Parser) current() token {
	return p.tokens[p.pos]
}

func (p *Parser) previous() token {
	return p.tokens[p.pos-1]
}
