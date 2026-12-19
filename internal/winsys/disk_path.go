package winsys

import "strings"

// longPathFrom is the length of a full path, in 16-bit characters, from which
// diskSpacePath writes the path in the long form. Windows limits a path in
// the classic form to 260 characters with the final zero, and the path of a
// folder to 12 characters fewer. The long form is also right for a path that
// is shorter than a limit, so the lower limit is the safe one.
const longPathFrom = 248

// diskSpacePath prepares the path of a folder for GetDiskFreeSpaceEx. It
// changes a path in two cases and returns every other path as it is.
//
// A UNC path gets a backslash at its end when it has none. Windows documents
// that a UNC name must end with one. The root of a share, `\\server\share`,
// is the usual path that does not.
//
// A full path of longPathFrom characters or more is written in the long
// form: `\\?\` in front of a drive path, and `\\?\UNC\` in the place of the
// two backslashes of a UNC path. Windows takes a path in the long form as it
// is written. So diskSpacePath makes these changes, which Windows makes to a
// path in the classic form: a slash becomes a backslash, and an empty
// element, a `.` element, and a `..` element with the element before it are
// left out. It keeps a dot or a space at the end of an element. Windows takes
// those away from a path in the classic form in some cases.
//
// A path that is not full stays as it is, whatever its length, because the
// long form has no relative paths. A path that already starts with `\\?\` or
// `\\.\` stays as it is as well.
func diskSpacePath(path string) string {
	if isDevicePath(path) {
		return path
	}
	if server, share, rest, ok := cutShare(path); ok {
		classic := path
		if !isSeparator(path[len(path)-1]) {
			classic += `\`
		}
		if utf16Length(classic) < longPathFrom {
			return classic
		}
		long := `\\?\UNC\` + server + `\` + share + `\`
		if elements := cleanElements(rest); len(elements) > 0 {
			long += strings.Join(elements, `\`) + `\`
		}
		return long
	}
	if drive, rest, ok := cutDrive(path); ok && utf16Length(path) >= longPathFrom {
		return `\\?\` + drive + `\` + strings.Join(cleanElements(rest), `\`)
	}
	return path
}

// isSeparator reports whether a character separates the elements of a
// Windows path.
func isSeparator(char byte) bool {
	return char == '\\' || char == '/'
}

// isDevicePath reports whether a path starts with `\\?\` or `\\.\`.
func isDevicePath(path string) bool {
	return len(path) >= 4 && isSeparator(path[0]) && isSeparator(path[1]) &&
		(path[2] == '?' || path[2] == '.') && isSeparator(path[3])
}

// cutShare splits a UNC path into the server, the share and the rest. The
// result is false for a path that is not a UNC path with both names.
func cutShare(path string) (server, share, rest string, ok bool) {
	if len(path) < 3 || !isSeparator(path[0]) || !isSeparator(path[1]) {
		return "", "", "", false
	}
	server, afterServer := cutElement(path[2:])
	if server == "" || afterServer == "" {
		return "", "", "", false
	}
	share, rest = cutElement(afterServer[1:])
	if share == "" {
		return "", "", "", false
	}
	return server, share, rest, true
}

// cutDrive splits a full path on a drive into the drive, such as `K:`, and
// the rest. The result is false for every other path, also for a path such
// as `K:folder`, which is relative to the current folder of the drive.
func cutDrive(path string) (drive, rest string, ok bool) {
	if len(path) < 3 || path[1] != ':' || !isSeparator(path[2]) {
		return "", "", false
	}
	letter := path[0] | 0x20 // the small letter of an ASCII letter
	if letter < 'a' || letter > 'z' {
		return "", "", false
	}
	return path[:2], path[3:], true
}

// cutElement returns the part of a path before its first separator, and the
// rest from that separator on.
func cutElement(path string) (element, rest string) {
	for i := 0; i < len(path); i++ {
		if isSeparator(path[i]) {
			return path[:i], path[i:]
		}
	}
	return path, ""
}

// cleanElements returns the elements of the part of a path that follows its
// root. It leaves out an empty element and a `.` element. A `..` element
// takes the element before it away, and has no effect at the root.
func cleanElements(path string) []string {
	var elements []string
	for path != "" {
		var element string
		element, path = cutElement(path)
		if path != "" {
			path = path[1:]
		}
		switch element {
		case "", ".":
		case "..":
			if len(elements) > 0 {
				elements = elements[:len(elements)-1]
			}
		default:
			elements = append(elements, element)
		}
	}
	return elements
}

// utf16Length returns the number of 16-bit characters that Windows needs for
// a text. A character outside the first 65536 takes two of them.
func utf16Length(text string) int {
	length := 0
	for _, char := range text {
		length++
		if char >= 0x10000 {
			length++
		}
	}
	return length
}
