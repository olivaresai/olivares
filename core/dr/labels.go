// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package dr

// LabelsLeft are the entries a relabel left with the label they had because they have another name
// (a hard link): how many, and the path of the first ones.
type LabelsLeft struct {
	Count int
	Paths []string
}

func (l *LabelsLeft) add(path string) {
	if l.Count++; len(l.Paths) < 10 {
		l.Paths = append(l.Paths, path)
	}
}

// Join adds what o left.
func (l *LabelsLeft) Join(o LabelsLeft) {
	l.Count += o.Count
	if room := 10 - len(l.Paths); room > 0 {
		l.Paths = append(l.Paths, o.Paths[:min(len(o.Paths), room)]...)
	}
}
