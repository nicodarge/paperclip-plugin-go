package manifest

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// An issue is one report of a schema, worded as zod 4 words it. A hard issue (a wrong type or an option outside an
// enumeration) stops the refinements of every enclosing schema, which a soft one (a length, a pattern, a custom rule,
// an unrecognized key) does not.
type issue struct {
	path    []any
	message string
	hard    bool
}

// A schema validates a value that may be absent (undefined in JavaScript, as opposed to null) and returns its issues,
// with paths relative to the value.
type schema func(value any, present bool) []issue

func hardIssue(message string) []issue {
	return []issue{{message: message, hard: true}}
}

func invalidType(expected string, value any, present bool) []issue {
	return hardIssue(fmt.Sprintf("Invalid input: expected %s, received %s", expected, typeName(value, present)))
}

func under(segment any, issues []issue) []issue {
	for i := range issues {
		issues[i].path = append([]any{segment}, issues[i].path...)
	}
	return issues
}

func anyHard(issues []issue) bool {
	for _, i := range issues {
		if i.hard {
			return true
		}
	}
	return false
}

// A stringCheck returns the message of the issue it reports, or "" when the string passes. Zod counts code points.
type stringCheck func(s string) string

func nonEmpty() stringCheck {
	return func(s string) string {
		if s == "" {
			return "Too small: expected string to have >=1 characters"
		}
		return ""
	}
}

func maxLength(n int) stringCheck {
	return func(s string) string {
		if utf8.RuneCountInString(s) > n {
			return fmt.Sprintf("Too big: expected string to have <=%d characters", n)
		}
		return ""
	}
}

func matches(pattern, message string) stringCheck {
	re := regexp.MustCompile(pattern)
	return func(s string) string {
		if re.MatchString(s) {
			return ""
		}
		return message
	}
}

func notEqual(forbidden, message string) stringCheck {
	return func(s string) string {
		if s == forbidden {
			return message
		}
		return ""
	}
}

func str(checks ...stringCheck) schema {
	return func(value any, present bool) []issue {
		s, ok := value.(string)
		if !ok {
			return invalidType("string", value, present)
		}
		var issues []issue
		for _, check := range checks {
			if message := check(s); message != "" {
				issues = append(issues, issue{message: message})
			}
		}
		return issues
	}
}

func boolean() schema {
	return func(value any, present bool) []issue {
		if _, ok := value.(bool); !ok {
			return invalidType("boolean", value, present)
		}
		return nil
	}
}

// literalOne is z.literal(1).
func literalOne() schema {
	return func(value any, _ bool) []issue {
		if n, ok := value.(float64); ok && n == 1 {
			return nil
		}
		return hardIssue("Invalid input: expected 1")
	}
}

// oneOf is z.enum: any value outside the options, whatever its type, is an invalid option.
func oneOf(options []string) schema {
	quoted := make([]string, len(options))
	for i, option := range options {
		quoted[i] = `"` + option + `"`
	}
	message := "Invalid option: expected one of " + strings.Join(quoted, "|")
	return func(value any, _ bool) []issue {
		if s, ok := value.(string); ok {
			for _, option := range options {
				if s == option {
					return nil
				}
			}
		}
		return hardIssue(message)
	}
}

func optional(inner schema) schema {
	return func(value any, present bool) []issue {
		if !present {
			return nil
		}
		return inner(value, present)
	}
}

// array is z.array(item) with an optional bound on the item count (-1 for none). More items than maxItems is a hard
// issue that stops the check before it reads any item; fewer than minItems is a soft one, after the items.
func array(item schema, minItems, maxItems int) schema {
	return func(value any, present bool) []issue {
		items, ok := value.([]any)
		if !ok {
			return invalidType("array", value, present)
		}
		if maxItems >= 0 && len(items) > maxItems {
			return hardIssue(fmt.Sprintf("Too big: expected array to have <=%d items", maxItems))
		}
		var issues []issue
		for i, element := range items {
			issues = append(issues, under(i, item(element, true))...)
		}
		if minItems >= 0 && len(items) < minItems {
			issues = append(issues, issue{message: fmt.Sprintf("Too small: expected array to have >=%d items", minItems)})
		}
		return issues
	}
}

type field struct {
	name   string
	schema schema
}

// shape is a z.object: its fields in declaration order, what to report for a key it does not declare (nothing
// when unknown is nil), and a refinement that runs on the decoded object unless an issue was hard.
type shape struct {
	fields  []field
	unknown func(keys []string) string
	refine  func(o *object) []issue
}

func (s shape) schema() schema {
	return func(value any, present bool) []issue {
		o, ok := value.(*object)
		if !ok {
			return invalidType("object", value, present)
		}
		var issues []issue
		declared := make(map[string]bool, len(s.fields))
		for _, f := range s.fields {
			declared[f.name] = true
			fieldValue, fieldPresent := o.get(f.name)
			issues = append(issues, under(f.name, f.schema(fieldValue, fieldPresent))...)
		}
		if s.unknown != nil {
			var extra []string
			for _, key := range o.keys {
				if !declared[key] {
					extra = append(extra, key)
				}
			}
			if len(extra) > 0 {
				issues = append(issues, issue{message: s.unknown(extra)})
			}
		}
		if s.refine != nil && !anyHard(issues) {
			issues = append(issues, s.refine(o)...)
		}
		return issues
	}
}

// unrecognized words zod's strict-object report.
func unrecognized(keys []string) string {
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = quote(key)
	}
	if len(keys) == 1 {
		return "Unrecognized key: " + quoted[0]
	}
	return "Unrecognized keys: " + strings.Join(quoted, ", ")
}
