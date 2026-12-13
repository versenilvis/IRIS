package ctxcheck

import "slices"

func Validate(cmd, cwd string, d Dialect) Verdict {
	return validateParsed(Parse(cmd, d), cwd)
}

func validateParsed(parsed ParsedCommand, cwd string) Verdict {
	if parsed.IsUnknown {
		return Unknown
	}
	if len(parsed.Segments) == 0 {
		return Free
	}

	hasUnknown := false
	hasFree := false

	for _, seg := range parsed.Segments {
		if seg.IsUnknown {
			hasUnknown = true
			continue
		}
		if len(seg.Tokens) == 0 {
			continue
		}

		check := filesystemCheck(seg.Tokens)
		if check == nil {
			hasFree = true
			continue
		}
		v := check(seg.Tokens, cwd)
		switch v {
		case Invalid:
			return Invalid
		case Unknown:
			hasUnknown = true
		case Free:
			hasFree = true
		case Valid:
			// continue checking remaining segments
		}
	}

	if hasUnknown {
		return Unknown
	}
	if hasFree {
		return Free
	}
	return Valid
}

func filesystemCheck(tokens []string) func([]string, string) Verdict {
	if len(tokens) == 0 {
		return nil
	}
	switch cmd := tokens[0]; cmd {
	case "just":
		return ValidateJust
	case "make":
		return ValidateMake
	case "cd":
		return ValidateCd
	case "npx", "bunx":
		return ValidateNode
	default:
		if nodePackageManagers[cmd] {
			return ValidateNode
		}
		if interpreterNames[cmd] || slices.ContainsFunc(tokens, isExplicitPath) {
			return ValidatePathTokens
		}
		return nil
	}
}
