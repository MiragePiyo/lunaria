package tools

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/expr-lang/expr"
)

// Eval は式か add 302 300 を計算する。組み込み関数は使わない。
func Eval(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 200 {
		return "", false
	}
	if v, ok := evalOp(raw); ok {
		return formatNum(v), true
	}
	if strings.ContainsAny(raw, ";`\n") {
		return "", false
	}
	prog, err := expr.Compile(raw, mathOptions()...)
	if err != nil {
		return "", false
	}
	out, err := expr.Run(prog, mathEnv())
	if err != nil {
		return "", false
	}
	n, ok := asFloat(out)
	if !ok || math.IsNaN(n) || math.IsInf(n, 0) {
		return "", false
	}
	return formatNum(n), true
}

func evalOp(raw string) (float64, bool) {
	fields := strings.Fields(raw)
	if len(fields) != 3 {
		return 0, false
	}
	a, aerr := strconv.ParseFloat(fields[1], 64)
	b, berr := strconv.ParseFloat(fields[2], 64)
	if aerr != nil || berr != nil {
		return 0, false
	}
	switch strings.ToLower(fields[0]) {
	case "add":
		return a + b, true
	case "sub":
		return a - b, true
	case "mul":
		return a * b, true
	case "div":
		if b == 0 {
			return 0, false
		}
		return a / b, true
	case "mod":
		if b == 0 {
			return 0, false
		}
		return math.Mod(a, b), true
	case "pow":
		return math.Pow(a, b), true
	default:
		return 0, false
	}
}

func mathEnv() map[string]any {
	return map[string]any{"pi": math.Pi, "e": math.E}
}

func mathOptions() []expr.Option {
	fn := func(name string, f func(float64) float64) expr.Option {
		return expr.Function(name, func(params ...any) (any, error) {
			if len(params) != 1 {
				return nil, fmt.Errorf("arity")
			}
			n, ok := asFloat(params[0])
			if !ok {
				return nil, fmt.Errorf("type")
			}
			return f(n), nil
		}, new(func(float64) float64))
	}
	fn2 := func(name string, f func(float64, float64) float64) expr.Option {
		return expr.Function(name, func(params ...any) (any, error) {
			if len(params) != 2 {
				return nil, fmt.Errorf("arity")
			}
			a, aok := asFloat(params[0])
			b, bok := asFloat(params[1])
			if !aok || !bok {
				return nil, fmt.Errorf("type")
			}
			return f(a, b), nil
		}, new(func(float64, float64) float64))
	}
	return []expr.Option{
		expr.DisableAllBuiltins(),
		expr.Env(mathEnv()),
		fn("abs", math.Abs),
		fn("sqrt", math.Sqrt),
		fn("floor", math.Floor),
		fn("ceil", math.Ceil),
		fn("round", math.Round),
		fn("sin", math.Sin),
		fn("cos", math.Cos),
		fn("tan", math.Tan),
		fn("log", math.Log),
		fn("log10", math.Log10),
		fn("exp", math.Exp),
		fn2("pow", math.Pow),
		fn2("min", math.Min),
		fn2("max", math.Max),
	}
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func formatNum(n float64) string {
	if math.Abs(n-math.Round(n)) < 1e-9 {
		return strconv.FormatInt(int64(math.Round(n)), 10)
	}
	return strconv.FormatFloat(n, 'f', -1, 64)
}
