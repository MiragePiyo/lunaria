package prompts

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed skills/*.md
var skillFS embed.FS

// Skill は短い手順書。本文は load_skill まで出さない。
type Skill struct {
	Name string
	When string
	Body string
}

// LoadSkills は埋め込みを読み、dir/skills があれば同名ファイルで上書きする。
func LoadSkills(dir string) ([]Skill, error) {
	out, err := readSkillFS(skillFS)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return out, nil
	}
	over, err := readSkillDir(dir)
	if err != nil {
		return nil, err
	}
	by := map[string]Skill{}
	for _, s := range out {
		by[s.Name] = s
	}
	for _, s := range over {
		by[s.Name] = s
	}
	return sortSkills(by), nil
}

// SkillIndex はシステムプロンプトに置く1行。
func SkillIndex(list []Skill) string {
	if len(list) == 0 {
		return ""
	}
	parts := make([]string, 0, len(list))
	for _, s := range list {
		if s.Name == "html" {
			continue
		}
		parts = append(parts, s.Name+"="+s.When)
	}
	return "技能: " + strings.Join(parts, " / ") + "。本文は load_skill。雑談では道具を使わない。"
}

// HTMLBody は HTML 技能の本文。雑談の索引には出さない。
func HTMLBody(list []Skill) string {
	for _, s := range list {
		if s.Name == "html" {
			return s.Body
		}
	}
	return ""
}

func readSkillFS(fsys embed.FS) ([]Skill, error) {
	entries, err := fs.ReadDir(fsys, "skills")
	if err != nil {
		return nil, err
	}
	by := map[string]Skill{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		b, err := fsys.ReadFile("skills/" + e.Name())
		if err != nil {
			return nil, err
		}
		s, err := parseSkill(string(b))
		if err != nil {
			return nil, err
		}
		by[s.Name] = s
	}
	return sortSkills(by), nil
}

func readSkillDir(dir string) ([]Skill, error) {
	root := filepath.Join(dir, "skills")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	by := map[string]Skill{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			return nil, err
		}
		s, err := parseSkill(string(b))
		if err != nil {
			return nil, err
		}
		by[s.Name] = s
	}
	return sortSkills(by), nil
}

func parseSkill(raw string) (Skill, error) {
	text := strings.TrimSpace(raw)
	if !strings.HasPrefix(text, "---") {
		return Skill{}, errSkill("frontmatter がありません")
	}
	rest := text[3:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return Skill{}, errSkill("frontmatter が閉じていません")
	}
	head := rest[:end]
	body := strings.TrimSpace(rest[end+4:])
	var name, when string
	for _, line := range strings.Split(head, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(k) {
		case "name":
			name = strings.TrimSpace(v)
		case "when":
			when = strings.TrimSpace(v)
		}
	}
	if name == "" || when == "" || body == "" {
		return Skill{}, errSkill("name と when と本文が要る")
	}
	return Skill{Name: name, When: when, Body: body}, nil
}

func sortSkills(by map[string]Skill) []Skill {
	out := make([]Skill, 0, len(by))
	for _, s := range by {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

type skillError string

func (e skillError) Error() string { return string(e) }

func errSkill(msg string) error { return skillError(msg) }
