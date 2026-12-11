// Package prompts holds Lunaria's startup prompt files.
package prompts

import (
	_ "embed"
	"os"
	"path/filepath"
	"strings"
)

//go:embed soul.md
var soulEmbed string

//go:embed identity.md
var identityEmbed string

//go:embed rules.md
var rulesEmbed string

// Set is the stable prompt files plus the skill index and scene files.
type Set struct {
	Soul     string
	Identity string
	Rules    string
	Skills   []Skill
	Scenes   map[string]string
}

// Load returns the embedded prompts. When dir is non-empty, a file in that
// directory replaces the embedded copy of the same name.
func Load(dir string) (Set, error) {
	set := Set{
		Soul:     soulEmbed,
		Identity: identityEmbed,
		Rules:    rulesEmbed,
	}
	skills, err := LoadSkills(dir)
	if err != nil {
		return Set{}, err
	}
	set.Skills = skills
	set.Scenes, err = LoadScenes(dir)
	if err != nil {
		return Set{}, err
	}
	if dir == "" {
		return set, nil
	}
	set.Soul, err = override(dir, "soul.md", set.Soul)
	if err != nil {
		return Set{}, err
	}
	set.Identity, err = override(dir, "identity.md", set.Identity)
	if err != nil {
		return Set{}, err
	}
	set.Rules, err = override(dir, "rules.md", set.Rules)
	if err != nil {
		return Set{}, err
	}
	return set, nil
}

func override(dir, name, fallback string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		if os.IsNotExist(err) {
			return fallback, nil
		}
		return "", err
	}
	text := string(b)
	if strings.TrimSpace(text) == "" {
		return fallback, nil
	}
	return text, nil
}
