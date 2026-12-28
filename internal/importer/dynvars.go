package importer

import (
	"fmt"
	"strconv"
	"strings"
)

// timeDynamic translates the time variables of .http files and Postman into
// brench's time template functions, filled in for every request:
//
//	{{$timestamp}}                 {{timestamp}}           (JetBrains, REST Client, Postman)
//	{{$timestamp -3 h}}            {{timestamp "-3h"}}     (REST Client offset)
//	{{$isoTimestamp}}              {{now "iso8601"}}       (JetBrains, Postman)
//	{{$datetime iso8601}}          {{now "iso8601"}}       (REST Client)
//	{{$datetime rfc1123 1 d}}      {{now "rfc1123" "24h"}}
//	{{$datetime "DD-MM-YYYY"}}     {{now "02-01-2006"}}
//	{{$localDatetime iso8601}}     {{localNow "rfc3339"}}
//
// ok false with a reason means the variable is a time variable brench
// cannot express (a month or year offset, a format token it has no layout
// for); ok false and no reason means it is not a time variable.
func timeDynamic(name, args string) (out, reason string, ok bool) {
	switch name {
	case "$timestamp":
		off, why := restOffset(args)
		if why != "" {
			return "", why, false
		}
		if off == "" {
			return "{{timestamp}}", "", true
		}
		return `{{timestamp "` + off + `"}}`, "", true
	case "$isoTimestamp":
		if strings.TrimSpace(args) != "" {
			return "", "", false
		}
		return `{{now "iso8601"}}`, "", true
	case "$datetime", "$localDatetime":
		fn := "now"
		if name == "$localDatetime" {
			fn = "localNow"
		}
		format, rest := splitFormat(args)
		layout := ""
		switch {
		case format == "":
			return "", name + " needs a format (rfc1123, iso8601 or a quoted one)", false
		case strings.EqualFold(format, "iso8601"):
			layout = "iso8601"
			if fn == "localNow" {
				layout = "rfc3339" // dayjs format(): 2026-12-28T11:20:30+01:00
			}
		case strings.EqualFold(format, "rfc1123"):
			layout = "rfc1123"
		case strings.HasPrefix(format, `"`) || strings.HasPrefix(format, `'`):
			l, why := dayjsLayout(strings.Trim(format, `"'`))
			if why != "" {
				return "", fmt.Sprintf("%s format %s: %s", name, format, why), false
			}
			layout = l
		default:
			return "", fmt.Sprintf("%s format %s: want rfc1123, iso8601 or a quoted format", name, format), false
		}
		off, why := restOffset(rest)
		if why != "" {
			return "", why, false
		}
		out := "{{" + fn + " " + strconv.Quote(layout)
		if off != "" {
			out += " " + strconv.Quote(off)
		}
		return out + "}}", "", true
	}
	return "", "", false
}

// splitFormat splits `"DD-MM-YYYY" 1 d` into the format and the rest.
func splitFormat(args string) (format, rest string) {
	args = strings.TrimSpace(args)
	if args == "" {
		return "", ""
	}
	if q := args[0]; q == '"' || q == '\'' {
		if end := strings.IndexByte(args[1:], q); end >= 0 {
			return args[:end+2], strings.TrimSpace(args[end+2:])
		}
		return args, ""
	}
	f, r, _ := strings.Cut(args, " ")
	return f, strings.TrimSpace(r)
}

// restOffset reads REST Client's offset, `-3 h` or `1 d`, as a Go duration
// text for brench's time functions ("-3h", "1d"). Months and years have no
// fixed length, so they are refused with a reason.
func restOffset(args string) (off, reason string) {
	f := strings.Fields(args)
	switch len(f) {
	case 0:
		return "", ""
	case 2:
	default:
		return "", fmt.Sprintf("offset %q: want a number and a unit, such as -3 h", args)
	}
	n, err := strconv.Atoi(f[0])
	if err != nil {
		return "", fmt.Sprintf("offset %q: want a number and a unit, such as -3 h", args)
	}
	unit := ""
	switch f[1] {
	case "w", "d", "h", "m", "s", "ms":
		unit = f[1]
	case "M", "y", "Q":
		return "", fmt.Sprintf("offset %q: months and years have no fixed length; use days (d) or a fixed value", args)
	default:
		return "", fmt.Sprintf("offset %q: unknown unit %s (w, d, h, m, s, ms)", args, f[1])
	}
	if n == 0 {
		return "", ""
	}
	return strconv.Itoa(n) + unit, ""
}

// dayjsTokens maps dayjs format tokens (REST Client's custom $datetime
// formats) to Go layout pieces, longest first.
var dayjsTokens = []struct{ tok, layout string }{
	{"YYYY", "2006"}, {"YY", "06"},
	{"MMMM", "January"}, {"MMM", "Jan"}, {"MM", "01"}, {"M", "1"},
	{"dddd", "Monday"}, {"ddd", "Mon"},
	{"DD", "02"}, {"D", "2"},
	{"HH", "15"},
	{"hh", "03"}, {"h", "3"},
	{"mm", "04"}, {"m", "4"},
	{"ss", "05"}, {"s", "5"},
	{"SSS", "000"},
	{"A", "PM"}, {"a", "pm"},
	{"ZZ", "-0700"}, {"Z", "-07:00"},
}

// dayjsLayout converts a dayjs format to a Go layout. Text in [brackets]
// is literal. Other letters or digits outside a token are refused: Go
// would read some of them as layout tokens.
func dayjsLayout(f string) (layout, reason string) {
	var b strings.Builder
	for i := 0; i < len(f); {
		if f[i] == '[' {
			end := strings.IndexByte(f[i:], ']')
			if end < 0 {
				return "", "an unclosed ["
			}
			lit := f[i+1 : i+end]
			if goLayoutWord(lit) {
				return "", fmt.Sprintf("the literal text [%s] would be read as part of a Go layout", lit)
			}
			b.WriteString(lit)
			i += end + 1
			continue
		}
		matched := false
		for _, t := range dayjsTokens {
			if strings.HasPrefix(f[i:], t.tok) {
				b.WriteString(t.layout)
				i += len(t.tok)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		c := f[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
			return "", fmt.Sprintf("brench has no equivalent for %q", f[i:i+1])
		}
		b.WriteByte(c)
		i++
	}
	return b.String(), ""
}

// goLayoutWord reports whether literal text holds something Go's time
// layout would replace (digits, Jan, Mon, MST, PM, pm).
func goLayoutWord(s string) bool {
	if strings.ContainsAny(s, "0123456789") {
		return true
	}
	for _, w := range []string{"Jan", "Mon", "MST", "PM", "pm"} {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// dynamicReason says why a time or JetBrains $random variable could not
// be translated, or "".
func dynamicReason(expr string) string {
	name, args, _ := strings.Cut(expr, " ")
	if _, why, _ := timeDynamic(name, strings.TrimSpace(args)); why != "" {
		return why
	}
	return fakerReason(name)
}
