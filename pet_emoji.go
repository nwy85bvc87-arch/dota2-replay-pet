package main

import "strings"

const (
	emojiSmile = iota
	emojiLaugh
	emojiThumb
	emojiCool
	emojiPig
	emojiAngry
	emojiCry
	emojiShock
	emojiSleep
	emojiRice
	emojiCrown
	emojiStar
)

type dialogueGlyph struct {
	text  string
	emoji int // -1 represents ordinary text.
}

// Keep emoji sequences and game timecodes together during typing and wrapping.
func dialogueGlyphs(text string) []dialogueGlyph {
	runes := []rune(text)
	out := make([]dialogueGlyph, 0, len(runes))
	for i := 0; i < len(runes); {
		end, first := i+1, runes[i]
		emoji := -1
		if first == '\r' || first == '\n' {
			if first == '\r' && end < len(runes) && runes[end] == '\n' {
				end++
			}
			out = append(out, dialogueGlyph{"\n", -1})
			i = end
			continue
		}
		if first == '\x00' {
			i = end
			continue
		}
		if first >= '0' && first <= '9' && len(runes)-i >= 4 {
			part := string(runes[i:min(i+7, len(runes))])
			if match := reviewClock.FindStringIndex(part); match != nil && match[0] == 0 {
				stamp := part[:match[1]]
				out = append(out, dialogueGlyph{stamp, -1})
				i += len([]rune(stamp))
				continue
			}
		}
		if emojiPresentation(first) || end < len(runes) && runes[end] == '\ufe0f' {
			emoji = emojiExpression(first)
		}
		if end < len(runes) && runes[end] == '\ufe0e' {
			emoji = -1
		}
		if first >= '0' && first <= '9' || first == '#' || first == '*' {
			mark := end
			if mark < len(runes) && runes[mark] == '\ufe0f' {
				mark++
			}
			if mark < len(runes) && runes[mark] == '\u20e3' {
				end, emoji = mark+1, emojiSmile
			}
		}
		if emoji >= 0 {
			if isRegional(first) && end < len(runes) && isRegional(runes[end]) {
				end++
			}
			for end < len(runes) {
				r := runes[end]
				switch {
				case r == '\ufe0f' || r >= 0x1f3fb && r <= 0x1f3ff || r >= 0xe0020 && r <= 0xe007f:
					end++
				case r == '\u200d' && end+1 < len(runes) && emojiPresentation(runes[end+1]):
					end += 2
				default:
					goto complete
				}
			}
		} else if end < len(runes) && runes[end] == '\ufe0e' {
			end++
		}
	complete:
		out = append(out, dialogueGlyph{string(runes[i:end]), emoji})
		i = end
	}
	return out
}

func isRegional(r rune) bool { return r >= 0x1f1e6 && r <= 0x1f1ff }

func emojiPresentation(r rune) bool {
	return r >= 0x1f000 && r <= 0x1faff ||
		r >= 0x2600 && r <= 0x27bf ||
		r >= 0x231a && r <= 0x231b ||
		r >= 0x23e9 && r <= 0x23f3 ||
		r == 0x2b50 || r == 0x2b55
}

func emojiExpression(r rune) int {
	for i, symbols := range [...]string{
		"😀😃😄😊🙂😉😋😁🙃",
		"😂🤣😆😹",
		"👍👏🙌👌🤝✌✊🤜🤛💪✅",
		"😎🕶😏🤓",
		"🐷🐖🐽",
		"😡😠😤🤬💢👎",
		"😭😢🥺💔😿",
		"😮😲🤯😱😳😨😯",
		"😴💤🥱😪",
		"🍚🍙🥣🍜😛🤤",
		"👑🏆🥇🏅",
		"⭐🌟✨💫🤩🎉🎊🔥❤♥💖💙",
	} {
		if strings.ContainsRune(symbols, r) {
			return i
		}
	}
	return emojiSmile
}

func dialoguePrefix(text string, count int) string {
	var b strings.Builder
	glyphs := dialogueGlyphs(text)
	for _, glyph := range glyphs[:min(max(0, count), len(glyphs))] {
		b.WriteString(glyph.text)
	}
	return b.String()
}
