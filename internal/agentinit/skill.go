package agentinit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// globalSkills are the embedded skills installed under ~/.agents/skills and
// linked into the skill directory of every agent that needs one.
var globalSkills = []struct {
	name  string
	files []string
}{
	{name: globalSkillName, files: []string{"SKILL.md", "agents/openai.yaml"}},
	{name: "mnemo-doctor", files: []string{"SKILL.md", "agents/openai.yaml"}},
}

type skillSymlink struct {
	link   string
	target string
}

// InstallGlobalSkill copies the embedded mnemo skills to the canonical global
// path and links agent-specific skill directories to them.
func InstallGlobalSkill(home string) ([]string, error) {
	return installGlobalSkill(home, SupportedAgents)
}

// InstallGlobalSkillForAgents copies the embedded mnemo skills to the canonical
// global path and links only the requested agents' skill directories.
func InstallGlobalSkillForAgents(home string, agents []string) ([]string, error) {
	return installGlobalSkill(home, agents)
}

// skillAssets is the authoritative inventory shared by installation and doctor.
func skillAssets() []assetTarget {
	var targets []assetTarget
	for _, skill := range globalSkills {
		for _, rel := range skill.files {
			targets = append(targets, assetTarget{
				Asset: "skills/" + skill.name + "/" + rel,
				Path:  filepath.Join(".agents", "skills", skill.name, filepath.FromSlash(rel)),
				Mode:  0644,
			})
		}
	}
	return targets
}

func installGlobalSkill(home string, agents []string) ([]string, error) {
	updated, err := writeSetupAssets(home, skillAssets())
	if err != nil {
		return nil, err
	}
	for _, skill := range globalSkills {
		destRoot := filepath.Join(home, ".agents", "skills", skill.name)
		for _, link := range globalSkillSymlinks(home, destRoot, skill.name, agents) {
			if err := ensureDirSymlink(link.link, link.target); err != nil {
				return nil, err
			}
			updated = append(updated, link.link)
		}
	}
	return updated, nil
}

// CheckSkills verifies the managed skills and the agent's discovery links.
// Doctor repairs failures through the existing setup refresh path.
func CheckSkills(home, agent string) Check {
	id := "skills." + agent
	if _, ok := Spec(agent); !ok {
		return checkError(agent, id, "unknown agent", "")
	}
	if drift := checkManagedAssets(home, agent, id, skillAssets()); drift.ID != "" {
		return drift
	}
	for _, skill := range globalSkills {
		destRoot := filepath.Join(home, ".agents", "skills", skill.name)
		for _, link := range globalSkillSymlinks(home, destRoot, skill.name, []string{agent}) {
			info, err := os.Lstat(link.link)
			if errors.Is(err, os.ErrNotExist) {
				return checkWarning(agent, id, "managed skill link is missing", link.link)
			}
			if err != nil {
				return checkError(agent, id, "inspect skill link: "+err.Error(), link.link)
			}
			if info.Mode()&os.ModeSymlink == 0 || !sameSymlinkTarget(link.link, link.target) {
				return checkWarning(agent, id, "managed skill link does not point to the canonical skill", link.link)
			}
		}
	}
	return checkOK(agent, id, "managed skills match the installed binary", filepath.Join(home, ".agents", "skills"))
}

func globalSkillSymlinks(home, destRoot, name string, agents []string) []skillSymlink {
	var symlinks []skillSymlink
	for _, agent := range agents {
		spec, ok := Spec(agent)
		if !ok || spec.Skill.SkillsDir == nil {
			continue
		}
		symlinks = append(symlinks, skillSymlink{
			link:   filepath.Join(spec.Skill.SkillsDir(home), name),
			target: destRoot,
		})
	}
	return symlinks
}

func ensureDirSymlink(link, target string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		return fmt.Errorf("create skill link parent %s: %w", link, err)
	}

	info, err := os.Lstat(link)
	switch {
	case err == nil:
		if info.Mode()&os.ModeSymlink != 0 {
			if sameSymlinkTarget(link, target) {
				return nil
			}
			if removeErr := os.Remove(link); removeErr != nil {
				return fmt.Errorf("replace skill symlink %s: %w", link, removeErr)
			}
			break
		}
		return fmt.Errorf("skill link path %s exists and is not a symlink", link)
	case !os.IsNotExist(err):
		return fmt.Errorf("stat skill link %s: %w", link, err)
	}

	if err := os.Symlink(target, link); err != nil {
		return fmt.Errorf("create skill symlink %s -> %s: %w", link, target, err)
	}
	return nil
}

// sameSymlinkTarget reports whether link already points at target, comparing
// resolved paths so symlinked parents (such as /var on macOS) still match.
func sameSymlinkTarget(link, target string) bool {
	if current, err := os.Readlink(link); err == nil && current == target {
		return true
	}
	current, err := filepath.EvalSymlinks(link)
	if err != nil {
		return false
	}
	resolved, err := filepath.EvalSymlinks(target)
	return err == nil && current == resolved
}
