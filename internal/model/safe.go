package model

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Values the user types end up inside nginx directives unquoted (server
// names, upstream server lines, hash keys, error_page targets, file paths).
// A `;`, a brace, a quote, a `#` or a line break there would end the
// directive and let the value write configuration of its own. These checks
// run when a value is parsed and again on every state check, so a value
// that reached state.json another way (a hand edit, a migration) is caught
// before it is rendered (RP-26).

var (
	// Docker container, compose project and service names, linked app names.
	nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	// Address hosts: DNS names, IPv4 and IPv6 literals.
	addrHostRE = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)
	// hash keys: nginx variables and literal text, e.g. $request_uri or
	// $cookie_session$arg_v.
	hashKeyRE = regexp.MustCompile(`^[$A-Za-z0-9_]+$`)
)

// unsafeRune reports a rune that cannot appear in an unquoted nginx value.
func unsafeRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune(";{}\"'#", r)
}

// ConfWord checks a value rendered unquoted as one nginx token: no
// whitespace, control characters or any of ; { } " ' #. A backslash is
// allowed (regex server names need it; nginx keeps the escaped character
// inside the token).
func ConfWord(field, v string) error {
	if strings.IndexFunc(v, unsafeRune) >= 0 {
		return Problem{Code: "RP-26", Msg: fmt.Sprintf("%s %q contains a space, a line break or one of ; { } \" ' # — nginx would read it as more than one value", field, v)}
	}
	return nil
}

// ValidName checks a container, project, service or app name.
func ValidName(field, v string) error {
	if !nameRE.MatchString(v) || len(v) > 253 {
		return Problem{Code: "RP-26", Msg: fmt.Sprintf("%s %q is not a valid name (letters, digits, _ . - and starting with a letter or digit)", field, v)}
	}
	return nil
}

// ValidHashKey checks a hash method key (LB-01).
func ValidHashKey(v string) error {
	if !hashKeyRE.MatchString(v) {
		return Problem{Code: "RP-26", Msg: fmt.Sprintf("hash key %q may only hold nginx variables and letters, digits and _ (e.g. $request_uri)", v)}
	}
	return nil
}

// memberRefProblem checks the parts of a member that are rendered.
func memberRefProblem(m Member) error {
	switch m.Kind {
	case KindContainer:
		if err := ValidName("container", m.Ref); err != nil {
			return err
		}
	case KindService:
		proj, svc, _ := strings.Cut(m.Ref, "/")
		if proj != "" {
			if err := ValidName("project", proj); err != nil {
				return err
			}
		}
		if err := ValidName("service", svc); err != nil {
			return err
		}
		if m.App != "" {
			if err := ValidName("app", m.App); err != nil {
				return err
			}
		}
	case KindAddress:
		if !addrHostRE.MatchString(m.Ref) {
			return Problem{Code: "RP-26", Msg: fmt.Sprintf("address %q is not a hostname or an IP address", m.Ref)}
		}
	case KindUnix, KindStatic:
		if err := ConfWord("path", m.Ref); err != nil {
			return err
		}
	}
	if m.Host != "" && !addrHostRE.MatchString(m.Host) {
		return Problem{Code: "RP-26", Msg: fmt.Sprintf("member host %q is not a hostname or an IP address", m.Host)}
	}
	return nil
}
