package wire

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// conditionToken splits a Molang expression as far as permutations use it.
var conditionToken = regexp.MustCompile(`^\s*('[^']*'|\d+(?:\.\d+)?f?|\.\d+f?|[A-Za-z_][\w.]*|&&|\|\||[=!<>]=|[!<>()+\-*/?:,])`)

var errCondition = errors.New("unsupported condition")

// evalCondition evaluates a permutation's Molang condition for a block state.
// Only what such a condition can depend on is supported: the block's states,
// numbers, strings and operators.
func evalCondition(condition string, states map[string]any) (bool, error) {
	var tokens []string
	for rest := strings.TrimRight(condition, " \t\r\n;"); rest != ""; {
		m := conditionToken.FindStringSubmatch(rest)
		if m == nil {
			return false, fmt.Errorf("%w: %q", errCondition, condition)
		}
		tokens, rest = append(tokens, m[1]), rest[len(m[0]):]
	}
	c := conditionParser{tokens: tokens, states: states}
	v := c.binary(0)
	if c.failed || len(c.tokens) != 0 {
		return false, fmt.Errorf("%w: %q", errCondition, condition)
	}
	return truthy(v), nil
}

// conditionParser evaluates while it parses. Values are float64 or string.
type conditionParser struct {
	tokens []string
	states map[string]any
	failed bool
}

func (c *conditionParser) next() string {
	if len(c.tokens) == 0 {
		c.failed = true
		return ""
	}
	t := c.tokens[0]
	c.tokens = c.tokens[1:]
	return t
}

func (c *conditionParser) accept(options ...string) (string, bool) {
	if len(c.tokens) > 0 {
		for _, o := range options {
			if c.tokens[0] == o {
				return c.next(), true
			}
		}
	}
	return "", false
}

func (c *conditionParser) expect(token string) {
	if _, ok := c.accept(token); !ok {
		c.failed = true
	}
}

// conditionLevels lists the binary operators, the loosest first.
var conditionLevels = [][]string{{"||"}, {"&&"}, {"==", "!="}, {"<", ">", "<=", ">="}, {"+", "-"}, {"*", "/"}}

func (c *conditionParser) binary(level int) any {
	if level == len(conditionLevels) {
		return c.unary()
	}
	left := c.binary(level + 1)
	for {
		op, ok := c.accept(conditionLevels[level]...)
		if !ok || c.failed {
			return left
		}
		left = c.operate(op, left, c.binary(level+1))
	}
}

func (c *conditionParser) operate(op string, left, right any) any {
	switch op {
	case "||":
		return number(truthy(left) || truthy(right))
	case "&&":
		return number(truthy(left) && truthy(right))
	case "==":
		return number(left == right)
	case "!=":
		return number(left != right)
	}
	a, aok := left.(float64)
	b, bok := right.(float64)
	if !aok || !bok {
		c.failed = true
		return 0.0
	}
	switch op {
	case "<":
		return number(a < b)
	case ">":
		return number(a > b)
	case "<=":
		return number(a <= b)
	case ">=":
		return number(a >= b)
	case "+":
		return a + b
	case "-":
		return a - b
	case "*":
		return a * b
	}
	if b == 0 {
		return 0.0
	}
	return a / b
}

func (c *conditionParser) unary() any {
	token := c.next()
	switch lower := strings.ToLower(token); {
	case token == "":
	case token == "!":
		return number(!truthy(c.unary()))
	case token == "-":
		if v, ok := c.unary().(float64); ok {
			return -v
		}
	case token == "(":
		v := c.binary(0)
		c.expect(")")
		return v
	case token[0] == '\'':
		return strings.Trim(token, "'")
	case lower == "true" || lower == "false":
		return number(lower == "true")
	case lower == "q.block_state" || lower == "query.block_state" || lower == "q.block_property" || lower == "query.block_property":
		c.expect("(")
		name, _ := c.unary().(string)
		c.expect(")")
		return c.state(name)
	default:
		if v, err := strconv.ParseFloat(strings.TrimSuffix(lower, "f"), 64); err == nil {
			return v
		}
	}
	c.failed = true
	return 0.0
}

func (c *conditionParser) state(name string) any {
	switch v := c.states[name].(type) {
	case string:
		return v
	case bool:
		return number(v)
	case uint8:
		return float64(v)
	case int32:
		return float64(v)
	case int:
		return float64(v)
	case int64:
		return float64(v)
	case float64:
		return v
	}
	c.failed = true
	return 0.0
}

func truthy(v any) bool {
	n, ok := v.(float64)
	return !ok && v != "" || n != 0
}

func number(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
