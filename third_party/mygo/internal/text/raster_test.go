package text

import "testing"

// ReleaseIdle drops the glyphs the atlases hold; the fast cache in front of
// them must go with them, or a window opened afterwards takes stale glyph
// positions from it and draws its text missing or garbled (bowel#714).
func TestReleaseIdleClearsFastGlyphCache(t *testing.T) {
	s := New()
	s.glyphFast = new([256]glyphFastEntry)
	s.glyphFast[7] = glyphFastEntry{key: glyphKey{id: 42}, entry: &atlasEntry{}}
	s.lastPlaceKey = placeKey{scale: 9}

	s.ReleaseIdle()

	if s.glyphFast[7].entry != nil || s.glyphFast[7].key != (glyphKey{}) {
		t.Error("ReleaseIdle left a fast glyph entry behind")
	}
	if s.lastPlaceKey != (placeKey{}) {
		t.Error("ReleaseIdle left the last glyph placement behind")
	}
}
