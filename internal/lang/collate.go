package lang

import (
	"strings"
	"unicode"
)

// Collate approximates String.prototype.localeCompare with no arguments
// (ICU's root collation, the CLDR/UCA default order) for @Sort (language.md
// section 3.4). It returns -1, 0 or 1.
//
// The approximation is a three-level UCA-style comparison:
//
//   - Primary: white space < ASCII punctuation and symbols (in the root
//     order `_-,;:!?.'"()[]{}@*/\&#%`^+<=>|~$`) < digits (compared as
//     characters, so "10" < "9") < Latin letters a-z < other characters by
//     code point. Accented Latin letters (Latin-1 Supplement and Latin
//     Extended-A) use their base letter; æ, œ, ĳ and ß expand to two letters.
//   - Secondary: accents, in the CLDR order acute < grave < breve <
//     circumflex < caron < ring < diaeresis < double acute < tilde < dot <
//     stroke < cedilla < ogonek < macron. An unaccented letter sorts first.
//   - Tertiary: lower case before upper case.
//
// Control characters are ignored. So "a" < "b" < "B" < "é" < "Z", as the
// fixtures expect. Scripts other than Latin, contractions and
// language-specific tailorings are not modeled.
func Collate(a, b string) int {
	ka, kb := collationKey(a), collationKey(b)
	for level := 0; level < 3; level++ {
		if c := compareInts(ka[level], kb[level]); c != 0 {
			return c
		}
	}
	return 0
}

const punctOrder = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"

// Secondary weights for combining marks (index+1 in CLDR root order).
var markOrder = []rune{0x0301, 0x0300, 0x0306, 0x0302, 0x030C, 0x030A, 0x0308, 0x030B, 0x0303, 0x0307, 0x0338, 0x0327, 0x0328, 0x0304}

type latinDecomp struct {
	base string // lower-case base letters
	mark rune   // combining mark, 0 for none
}

var latinTable = map[rune]latinDecomp{}

const (
	mAcute   = 0x0301
	mGrave   = 0x0300
	mBreve   = 0x0306
	mCirc    = 0x0302
	mCaron   = 0x030C
	mRing    = 0x030A
	mDiaer   = 0x0308
	mDAcute  = 0x030B
	mTilde   = 0x0303
	mDot     = 0x0307
	mStroke  = 0x0338
	mCedilla = 0x0327
	mOgonek  = 0x0328
	mMacron  = 0x0304
	mOther   = 0x0335
)

func init() {
	// Latin-1 Supplement, upper case U+00C0..U+00DE; lower case is +0x20.
	l1 := []struct {
		base string
		mark rune
	}{
		{"a", mGrave}, {"a", mAcute}, {"a", mCirc}, {"a", mTilde}, {"a", mDiaer}, {"a", mRing}, {"ae", mOther},
		{"c", mCedilla}, {"e", mGrave}, {"e", mAcute}, {"e", mCirc}, {"e", mDiaer},
		{"i", mGrave}, {"i", mAcute}, {"i", mCirc}, {"i", mDiaer}, {"d", mOther}, {"n", mTilde},
		{"o", mGrave}, {"o", mAcute}, {"o", mCirc}, {"o", mTilde}, {"o", mDiaer}, {"", 0}, {"o", mStroke},
		{"u", mGrave}, {"u", mAcute}, {"u", mCirc}, {"u", mDiaer}, {"y", mAcute}, {"z", mOther},
	}
	for i, d := range l1 {
		if d.base == "" {
			continue // × and ÷
		}
		latinTable[rune(0xC0+i)] = latinDecomp{d.base, d.mark}
		latinTable[rune(0xE0+i)] = latinDecomp{d.base, d.mark}
	}
	latinTable[0xDF] = latinDecomp{"ss", mOther}
	latinTable[0xFF] = latinDecomp{"y", mDiaer}
	// Latin Extended-A U+0100..U+017F, mostly upper/lower pairs.
	pairs := []struct {
		start rune
		base  string
		mark  rune
	}{
		{0x100, "a", mMacron}, {0x102, "a", mBreve}, {0x104, "a", mOgonek},
		{0x106, "c", mAcute}, {0x108, "c", mCirc}, {0x10A, "c", mDot}, {0x10C, "c", mCaron},
		{0x10E, "d", mCaron}, {0x110, "d", mStroke},
		{0x112, "e", mMacron}, {0x114, "e", mBreve}, {0x116, "e", mDot}, {0x118, "e", mOgonek}, {0x11A, "e", mCaron},
		{0x11C, "g", mCirc}, {0x11E, "g", mBreve}, {0x120, "g", mDot}, {0x122, "g", mCedilla},
		{0x124, "h", mCirc}, {0x126, "h", mStroke},
		{0x128, "i", mTilde}, {0x12A, "i", mMacron}, {0x12C, "i", mBreve}, {0x12E, "i", mOgonek},
		{0x132, "ij", mOther}, {0x134, "j", mCirc}, {0x136, "k", mCedilla},
		{0x14A, "n", mOther}, {0x14C, "o", mMacron}, {0x14E, "o", mBreve}, {0x150, "o", mDAcute}, {0x152, "oe", mOther},
		{0x154, "r", mAcute}, {0x156, "r", mCedilla}, {0x158, "r", mCaron},
		{0x15A, "s", mAcute}, {0x15C, "s", mCirc}, {0x15E, "s", mCedilla}, {0x160, "s", mCaron},
		{0x162, "t", mCedilla}, {0x164, "t", mCaron}, {0x166, "t", mStroke},
		{0x168, "u", mTilde}, {0x16A, "u", mMacron}, {0x16C, "u", mBreve}, {0x16E, "u", mRing}, {0x170, "u", mDAcute}, {0x172, "u", mOgonek},
		{0x174, "w", mCirc}, {0x176, "y", mCirc},
	}
	for _, p := range pairs {
		latinTable[p.start] = latinDecomp{p.base, p.mark}
		latinTable[p.start+1] = latinDecomp{p.base, p.mark}
	}
	// Odd-aligned pairs and singles.
	for r, d := range map[rune]latinDecomp{
		0x130: {"i", mDot}, 0x131: {"i", mOther}, 0x138: {"k", mOther},
		0x139: {"l", mAcute}, 0x13A: {"l", mAcute}, 0x13B: {"l", mCedilla}, 0x13C: {"l", mCedilla},
		0x13D: {"l", mCaron}, 0x13E: {"l", mCaron}, 0x13F: {"l", mDot}, 0x140: {"l", mDot},
		0x141: {"l", mStroke}, 0x142: {"l", mStroke}, 0x143: {"n", mAcute}, 0x144: {"n", mAcute},
		0x145: {"n", mCedilla}, 0x146: {"n", mCedilla}, 0x147: {"n", mCaron}, 0x148: {"n", mCaron},
		0x149: {"n", mOther}, 0x178: {"y", mDiaer}, 0x179: {"z", mAcute}, 0x17A: {"z", mAcute},
		0x17B: {"z", mDot}, 0x17C: {"z", mDot}, 0x17D: {"z", mCaron}, 0x17E: {"z", mCaron}, 0x17F: {"s", mOther},
	} {
		latinTable[r] = d
	}
	latinTable[0xDE] = latinDecomp{"z", mOther} // Þ sorts after z
	latinTable[0xFE] = latinDecomp{"z", mOther}
}

func markWeight(m rune) int {
	for i, x := range markOrder {
		if x == m {
			return i + 1
		}
	}
	return 100 + int(m&0xFF)
}

// collationKey returns the primary, secondary and tertiary weight lists.
func collationKey(s string) [3][]int {
	var k [3][]int
	add := func(p, sec, t int) {
		if p != 0 {
			k[0] = append(k[0], p)
		}
		k[1] = append(k[1], sec)
		k[2] = append(k[2], t)
	}
	for _, r := range s {
		upper := 0
		if unicode.IsUpper(r) {
			upper = 1
		}
		if d, ok := latinTable[r]; ok {
			for i, c := range d.base {
				add(letterPrimary(c), 0, upper)
				if i == len(d.base)-1 && d.mark != 0 {
					add(0, markWeight(d.mark), 0)
				}
			}
			continue
		}
		switch {
		case r >= 0x0300 && r <= 0x036F: // combining marks: secondary only
			add(0, markWeight(r), 0)
		case r < 0x20 && !isJSSpace(r), r == 0x7F, r >= 0x80 && r < 0xA0, r == 0x200B, r == 0x200C, r == 0x200D, r == 0xFEFF:
			// ignorable
		case isJSSpace(r):
			add(50+int(r&0x3F), 0, 0)
		case r < 0x80 && strings.ContainsRune(punctOrder, r):
			add(100+strings.IndexRune(punctOrder, r), 0, 0)
		case r >= '0' && r <= '9':
			add(500+int(r-'0'), 0, 0)
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z'):
			add(letterPrimary(unicode.ToLower(r)), 0, upper)
		case unicode.IsLetter(r):
			add(10000+int(unicode.ToLower(r)), 0, upper)
		case unicode.IsDigit(r):
			add(500+int(r%10), 1, 0)
		default:
			// Other symbols and punctuation sort with the symbols, by code point.
			add(200+int(r), 0, 0)
		}
	}
	return k
}

func letterPrimary(c rune) int { return 1000 + int(c-'a')*10 }

func compareInts(a, b []int) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(a) < len(b):
		return -1
	case len(a) > len(b):
		return 1
	}
	return 0
}
