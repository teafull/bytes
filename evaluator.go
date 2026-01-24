package bytes

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// evaluateCondition 评估条件表达式
// 支持的格式: "Field == 1", "Field != 0", "Field > 5", "HasFlag == true"
func evaluateCondition(condition string, parent reflect.Value) (bool, error) {
	condition = strings.TrimSpace(condition)

	// 支持布尔字段名
	if parent.FieldByName(condition).IsValid() {
		field := parent.FieldByName(condition)
		if field.Kind() == reflect.Bool {
			return field.Bool(), nil
		}
		return false, fmt.Errorf("field %s is not a bool", condition)
	}

	// 解析比较表达式
	operators := []string{"==", "!=", ">=", "<=", ">", "<"}
	for _, op := range operators {
		if strings.Contains(condition, op) {
			parts := strings.SplitN(condition, op, 2)
			if len(parts) != 2 {
				continue
			}
			fieldName := strings.TrimSpace(parts[0])
			valueStr := strings.TrimSpace(parts[1])

			field := parent.FieldByName(fieldName)
			if !field.IsValid() {
				return false, fmt.Errorf("field %s not found", fieldName)
			}

			return compareValues(field, op, valueStr)
		}
	}

	return false, fmt.Errorf("invalid condition: %s", condition)
}

// compareValues 比较字段值
func compareValues(field reflect.Value, op, valueStr string) (bool, error) {
	switch field.Kind() {
	case reflect.Bool:
		value := strings.ToLower(valueStr) == "true" || valueStr == "1"
		fieldValue := field.Bool()
		switch op {
		case "==":
			return fieldValue == value, nil
		case "!=":
			return fieldValue != value, nil
		default:
			return false, fmt.Errorf("invalid operator %s for bool", op)
		}

	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value, err := strconv.ParseInt(valueStr, 10, 64)
		if err != nil {
			return false, fmt.Errorf("invalid int value: %s", valueStr)
		}
		fieldValue := field.Int()
		return compareInts(int(fieldValue), op, int(value))

	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value, err := strconv.ParseUint(valueStr, 10, 64)
		if err != nil {
			return false, fmt.Errorf("invalid uint value: %s", valueStr)
		}
		fieldValue := field.Uint()
		return compareUints(uint(fieldValue), op, uint(value))

	case reflect.String:
		fieldValue := field.String()
		switch op {
		case "==":
			return fieldValue == valueStr, nil
		case "!=":
			return fieldValue != valueStr, nil
		default:
			return false, fmt.Errorf("invalid operator %s for string", op)
		}

	default:
		return false, fmt.Errorf("unsupported field kind: %s", field.Kind())
	}
}

func compareInts(a int, op string, b int) (bool, error) {
	switch op {
	case "==":
		return a == b, nil
	case "!=":
		return a != b, nil
	case ">":
		return a > b, nil
	case "<":
		return a < b, nil
	case ">=":
		return a >= b, nil
	case "<=":
		return a <= b, nil
	default:
		return false, fmt.Errorf("invalid operator: %s", op)
	}
}

func compareUints(a uint, op string, b uint) (bool, error) {
	switch op {
	case "==":
		return a == b, nil
	case "!=":
		return a != b, nil
	case ">":
		return a > b, nil
	case "<":
		return a < b, nil
	case ">=":
		return a >= b, nil
	case "<=":
		return a <= b, nil
	default:
		return false, fmt.Errorf("invalid operator: %s", op)
	}
}

// evaluateCount 评估计数表达式
// 支持的格式: "Field", "Field + 1", "Field * 2"
func evaluateCount(expr string, parent reflect.Value) (int, error) {
	expr = strings.TrimSpace(expr)

	// 直接字段名
	if parent.FieldByName(expr).IsValid() {
		field := parent.FieldByName(expr)
		switch field.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			return int(field.Int()), nil
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			return int(field.Uint()), nil
		default:
			return 0, fmt.Errorf("field %s is not an integer", expr)
		}
	}

	// 简单表达式解析 (只支持单个运算符)
	re := regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)\s*([\+\-\*\/])\s*(\d+)$`)
	matches := re.FindStringSubmatch(expr)
	if matches != nil {
		fieldName := matches[1]
		op := matches[2]
		value, err := strconv.Atoi(matches[3])
		if err != nil {
			return 0, err
		}

		field := parent.FieldByName(fieldName)
		if !field.IsValid() {
			return 0, fmt.Errorf("field %s not found", fieldName)
		}

		var fieldValue int
		switch field.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			fieldValue = int(field.Int())
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			fieldValue = int(field.Uint())
		default:
			return 0, fmt.Errorf("field %s is not an integer", fieldName)
		}

		switch op {
		case "+":
			return fieldValue + value, nil
		case "-":
			return fieldValue - value, nil
		case "*":
			return fieldValue * value, nil
		case "/":
			if value == 0 {
				return 0, fmt.Errorf("division by zero")
			}
			return fieldValue / value, nil
		default:
			return 0, fmt.Errorf("invalid operator: %s", op)
		}
	}

	// 尝试直接解析数字
	if num, err := strconv.Atoi(expr); err == nil {
		return num, nil
	}

	return 0, fmt.Errorf("invalid count expression: %s", expr)
}
