package prompts

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed scenes/*.md
var sceneFS embed.FS

// SceneNames はルータが返してよい場面。ファイル名と一致する。
var SceneNames = []string{
	"self-intro",
	"comfort",
	"teased",
	"praised",
	"mediate-fight",
	"greetings",
}

// NormalizeScene は知っている場面名だけを残す。空、none、未知はコアだけ。
func NormalizeScene(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == "none" || name == "null" {
		return ""
	}
	for _, known := range SceneNames {
		if name == known {
			return name
		}
	}
	return ""
}

// Scene は注入する本文。未知や none は空。
func (s Set) Scene(name string) string {
	name = NormalizeScene(name)
	if name == "" || s.Scenes == nil {
		return ""
	}
	return strings.TrimSpace(s.Scenes[name])
}

// InjectScene はシステムプロンプトの末尾に、その場面だけを足す。
func InjectScene(system, body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return system
	}
	if system != "" && !strings.HasSuffix(system, "\n") {
		system += "\n"
	}
	return system + "\n## 場面\n" + body + "\n"
}

// LoadScenes は埋め込みを読み、dir/scenes があれば同名ファイルで上書きする。
func LoadScenes(dir string) (map[string]string, error) {
	out, err := readSceneFS(sceneFS)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return out, nil
	}
	over, err := readSceneDir(dir)
	if err != nil {
		return nil, err
	}
	for name, body := range over {
		out[name] = body
	}
	return out, nil
}

func readSceneFS(fsys embed.FS) (map[string]string, error) {
	entries, err := fs.ReadDir(fsys, "scenes")
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		b, err := fsys.ReadFile("scenes/" + e.Name())
		if err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(e.Name(), ".md")
		body := strings.TrimSpace(string(b))
		if body == "" {
			return nil, errScene(name + " が空です")
		}
		out[name] = body
	}
	for _, name := range SceneNames {
		if strings.TrimSpace(out[name]) == "" {
			return nil, errScene(name + " がありません")
		}
	}
	return out, nil
}

func readSceneDir(dir string) (map[string]string, error) {
	root := filepath.Join(dir, "scenes")
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			return nil, err
		}
		body := strings.TrimSpace(string(b))
		if body == "" {
			continue
		}
		out[strings.TrimSuffix(e.Name(), ".md")] = body
	}
	return out, nil
}

type sceneError string

func (e sceneError) Error() string { return string(e) }

func errScene(msg string) error { return sceneError(msg) }
