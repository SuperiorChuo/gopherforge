package agentadapter

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxCalcExprBytes = 512
	maxCalcTokens    = 256
	maxCalcDepth     = 64
	maxCalcFuncArgs  = 64
)

type calcTokenKind int

const (
	calcTokEOF calcTokenKind = iota
	calcTokNumber
	calcTokIdent
	calcTokPlus
	calcTokMinus
	calcTokMul
	calcTokDiv
	calcTokMod
	calcTokPow
	calcTokLParen
	calcTokRParen
	calcTokComma
)

type calcToken struct {
	kind  calcTokenKind
	text  string
	value float64
}

// evaluateMathExpression safely evaluates a deterministic arithmetic expression
// with bounded depth, token count, and finite IEEE-754 results.
func evaluateMathExpression(expr string) (float64, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" || len(expr) > maxCalcExprBytes {
		return 0, fmt.Errorf("expression must be 1..%d bytes", maxCalcExprBytes)
	}
	tokens, err := tokenizeCalc(expr)
	if err != nil {
		return 0, err
	}
	p := &calcParser{tokens: tokens}
	val, err := p.parseAddSub(0)
	if err != nil {
		return 0, err
	}
	if p.peek().kind != calcTokEOF {
		return 0, fmt.Errorf("unexpected token %q", p.peek().text)
	}
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return 0, fmt.Errorf("result is not a finite number")
	}
	// Normalize negative zero to positive zero for deterministic JSON output.
	if val == 0 {
		val = 0
	}
	return val, nil
}

func tokenizeCalc(expr string) ([]calcToken, error) {
	var tokens []calcToken
	i := 0
	n := len(expr)
	for i < n {
		ch := expr[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' {
			i++
			continue
		}
		if len(tokens) >= maxCalcTokens {
			return nil, fmt.Errorf("expression exceeds maximum token count")
		}
		switch ch {
		case '+':
			tokens = append(tokens, calcToken{kind: calcTokPlus, text: "+"})
			i++
		case '-':
			tokens = append(tokens, calcToken{kind: calcTokMinus, text: "-"})
			i++
		case '*':
			tokens = append(tokens, calcToken{kind: calcTokMul, text: "*"})
			i++
		case '/':
			tokens = append(tokens, calcToken{kind: calcTokDiv, text: "/"})
			i++
		case '%':
			tokens = append(tokens, calcToken{kind: calcTokMod, text: "%"})
			i++
		case '^':
			tokens = append(tokens, calcToken{kind: calcTokPow, text: "^"})
			i++
		case '(':
			tokens = append(tokens, calcToken{kind: calcTokLParen, text: "("})
			i++
		case ')':
			tokens = append(tokens, calcToken{kind: calcTokRParen, text: ")"})
			i++
		case ',':
			tokens = append(tokens, calcToken{kind: calcTokComma, text: ","})
			i++
		default:
			if (ch >= '0' && ch <= '9') || ch == '.' {
				start := i
				seenDot := ch == '.'
				i++
				for i < n {
					c := expr[i]
					if c >= '0' && c <= '9' {
						i++
						continue
					}
					if c == '.' && !seenDot {
						seenDot = true
						i++
						continue
					}
					if c == 'e' || c == 'E' {
						i++
						if i < n && (expr[i] == '+' || expr[i] == '-') {
							i++
						}
						expDigits := 0
						for i < n && expr[i] >= '0' && expr[i] <= '9' {
							i++
							expDigits++
						}
						if expDigits == 0 {
							return nil, fmt.Errorf("invalid exponent in number")
						}
						break
					}
					break
				}
				raw := expr[start:i]
				v, err := strconv.ParseFloat(raw, 64)
				if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
					return nil, fmt.Errorf("invalid number %q", raw)
				}
				tokens = append(tokens, calcToken{kind: calcTokNumber, text: raw, value: v})
				continue
			}
			if unicode.IsLetter(rune(ch)) || ch == '_' {
				start := i
				i++
				for i < n && (unicode.IsLetter(rune(expr[i])) || unicode.IsDigit(rune(expr[i])) || expr[i] == '_') {
					i++
				}
				tokens = append(tokens, calcToken{kind: calcTokIdent, text: strings.ToLower(expr[start:i])})
				continue
			}
			return nil, fmt.Errorf("unsupported character %q", ch)
		}
	}
	tokens = append(tokens, calcToken{kind: calcTokEOF})
	return tokens, nil
}

type calcParser struct {
	tokens []calcToken
	pos    int
}

func (p *calcParser) peek() calcToken {
	if p.pos >= len(p.tokens) {
		return calcToken{kind: calcTokEOF}
	}
	return p.tokens[p.pos]
}

func (p *calcParser) next() calcToken {
	tok := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return tok
}

func (p *calcParser) parseAddSub(depth int) (float64, error) {
	if depth > maxCalcDepth {
		return 0, fmt.Errorf("expression nesting too deep")
	}
	left, err := p.parseMulDiv(depth + 1)
	if err != nil {
		return 0, err
	}
	for {
		tok := p.peek()
		if tok.kind != calcTokPlus && tok.kind != calcTokMinus {
			return left, nil
		}
		p.next()
		right, err := p.parseMulDiv(depth + 1)
		if err != nil {
			return 0, err
		}
		if tok.kind == calcTokPlus {
			left += right
		} else {
			left -= right
		}
		if math.IsNaN(left) || math.IsInf(left, 0) {
			return 0, fmt.Errorf("arithmetic overflow")
		}
	}
}

func (p *calcParser) parseMulDiv(depth int) (float64, error) {
	if depth > maxCalcDepth {
		return 0, fmt.Errorf("expression nesting too deep")
	}
	left, err := p.parseUnary(depth + 1)
	if err != nil {
		return 0, err
	}
	for {
		tok := p.peek()
		if tok.kind != calcTokMul && tok.kind != calcTokDiv && tok.kind != calcTokMod {
			return left, nil
		}
		p.next()
		right, err := p.parseUnary(depth + 1)
		if err != nil {
			return 0, err
		}
		switch tok.kind {
		case calcTokMul:
			left *= right
		case calcTokDiv:
			if right == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			left /= right
		case calcTokMod:
			if right == 0 {
				return 0, fmt.Errorf("modulo by zero")
			}
			left = math.Mod(left, right)
		}
		if math.IsNaN(left) || math.IsInf(left, 0) {
			return 0, fmt.Errorf("arithmetic overflow")
		}
	}
}

func (p *calcParser) parseUnary(depth int) (float64, error) {
	if depth > maxCalcDepth {
		return 0, fmt.Errorf("expression nesting too deep")
	}
	switch p.peek().kind {
	case calcTokPlus:
		p.next()
		return p.parseUnary(depth + 1)
	case calcTokMinus:
		p.next()
		val, err := p.parseUnary(depth + 1)
		if err != nil {
			return 0, err
		}
		return -val, nil
	default:
		return p.parsePower(depth + 1)
	}
}

func (p *calcParser) parsePower(depth int) (float64, error) {
	if depth > maxCalcDepth {
		return 0, fmt.Errorf("expression nesting too deep")
	}
	base, err := p.parsePrimary(depth + 1)
	if err != nil {
		return 0, err
	}
	if p.peek().kind == calcTokPow {
		p.next()
		exp, err := p.parseUnary(depth + 1)
		if err != nil {
			return 0, err
		}
		if math.Abs(exp) > 1000 {
			return 0, fmt.Errorf("exponent out of range")
		}
		res := math.Pow(base, exp)
		if math.IsNaN(res) || math.IsInf(res, 0) {
			return 0, fmt.Errorf("invalid exponentiation result")
		}
		return res, nil
	}
	return base, nil
}

func (p *calcParser) parsePrimary(depth int) (float64, error) {
	if depth > maxCalcDepth {
		return 0, fmt.Errorf("expression nesting too deep")
	}
	tok := p.next()
	switch tok.kind {
	case calcTokNumber:
		return tok.value, nil
	case calcTokLParen:
		val, err := p.parseAddSub(depth + 1)
		if err != nil {
			return 0, err
		}
		if p.next().kind != calcTokRParen {
			return 0, fmt.Errorf("missing closing parenthesis")
		}
		return val, nil
	case calcTokIdent:
		if p.peek().kind != calcTokLParen {
			switch tok.text {
			case "pi":
				return math.Pi, nil
			case "e":
				return math.E, nil
			default:
				return 0, fmt.Errorf("unknown identifier %q", tok.text)
			}
		}
		p.next() // consume '('
		var args []float64
		if p.peek().kind != calcTokRParen {
			for {
				if len(args) >= maxCalcFuncArgs {
					return 0, fmt.Errorf("function %s has too many arguments", tok.text)
				}
				arg, err := p.parseAddSub(depth + 1)
				if err != nil {
					return 0, err
				}
				args = append(args, arg)
				if p.peek().kind == calcTokComma {
					p.next()
					continue
				}
				break
			}
		}
		if p.next().kind != calcTokRParen {
			return 0, fmt.Errorf("missing closing parenthesis for %s", tok.text)
		}
		return evalCalcFunc(tok.text, args)
	default:
		return 0, fmt.Errorf("unexpected token %q", tok.text)
	}
}

func evalCalcFunc(name string, args []float64) (float64, error) {
	switch name {
	case "abs":
		if len(args) != 1 {
			return 0, fmt.Errorf("abs expects 1 argument")
		}
		return math.Abs(args[0]), nil
	case "round":
		if len(args) == 1 {
			return math.Round(args[0]), nil
		}
		if len(args) == 2 {
			digits := int(args[1])
			if float64(digits) != args[1] || digits < 0 || digits > 12 {
				return 0, fmt.Errorf("round precision must be integer 0..12")
			}
			factor := math.Pow(10, float64(digits))
			return math.Round(args[0]*factor) / factor, nil
		}
		return 0, fmt.Errorf("round expects 1 or 2 arguments")
	case "floor":
		if len(args) != 1 {
			return 0, fmt.Errorf("floor expects 1 argument")
		}
		return math.Floor(args[0]), nil
	case "ceil":
		if len(args) != 1 {
			return 0, fmt.Errorf("ceil expects 1 argument")
		}
		return math.Ceil(args[0]), nil
	case "sqrt":
		if len(args) != 1 || args[0] < 0 {
			return 0, fmt.Errorf("sqrt expects 1 non-negative argument")
		}
		return math.Sqrt(args[0]), nil
	case "min":
		if len(args) < 1 {
			return 0, fmt.Errorf("min expects at least 1 argument")
		}
		best := args[0]
		for _, v := range args[1:] {
			if v < best {
				best = v
			}
		}
		return best, nil
	case "max":
		if len(args) < 1 {
			return 0, fmt.Errorf("max expects at least 1 argument")
		}
		best := args[0]
		for _, v := range args[1:] {
			if v > best {
				best = v
			}
		}
		return best, nil
	case "sum":
		if len(args) < 1 {
			return 0, fmt.Errorf("sum expects at least 1 argument")
		}
		var total float64
		for _, v := range args {
			total += v
		}
		return total, nil
	case "avg":
		if len(args) < 1 {
			return 0, fmt.Errorf("avg expects at least 1 argument")
		}
		var total float64
		for _, v := range args {
			total += v
		}
		return total / float64(len(args)), nil
	default:
		return 0, fmt.Errorf("unknown function %q", name)
	}
}
