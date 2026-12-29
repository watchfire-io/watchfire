package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/models"
)

var sandboxGlobal bool

var sandboxCmd = &cobra.Command{
	Use:   "sandbox [global|on|off]",
	Short: "Show or change whether agents run sandboxed",
	Long: `Show or change whether this project's agents run inside the sandbox.

The sandbox is off until you turn it on. It keeps agents out of your
credentials and personal folders and lets them write only to the project and
to caches. The global setting applies to every project that follows it; a
project can override it either way:

  watchfire sandbox            show the project's setting and what it resolves to
  watchfire sandbox off        never sandbox this project's agents
  watchfire sandbox on         always sandbox them, whatever the global says
  watchfire sandbox global     follow the global setting again (the default)

  watchfire sandbox --global on    turn it on for every project that follows the global
  watchfire sandbox --global off   turn it off again (the default)

A single run can still be overridden with --sandbox / --no-sandbox. Changes
apply to the next agent that starts; running agents keep their sandbox.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runSandbox,
}

func init() {
	sandboxCmd.Flags().BoolVar(&sandboxGlobal, "global", false, "Show or change the global default instead of the project's setting")
	sandboxCmd.SilenceUsage = true
	rootCmd.AddCommand(sandboxCmd)
}

func runSandbox(_ *cobra.Command, args []string) error {
	settings, err := config.LoadSettings()
	if err != nil {
		return fmt.Errorf("failed to load settings: %w", err)
	}
	global := settings.Defaults.DefaultSandbox

	if sandboxGlobal {
		if len(args) == 1 {
			v := args[0]
			if v == "global" || v == "inherit" {
				return fmt.Errorf("the global setting is on or off")
			}
			if verr := models.ValidateGlobalSandbox(v); verr != nil {
				return verr
			}
			settings.Defaults.DefaultSandbox = models.NormalizeGlobalSandbox(v)
			if serr := config.SaveSettings(settings); serr != nil {
				return fmt.Errorf("failed to save settings: %w", serr)
			}
			global = settings.Defaults.DefaultSandbox
			fmt.Println(styleSuccess.Render("Global sandbox setting updated."))
		}
		fmt.Printf("Global sandbox: %s\n", describeSandbox(models.ResolveSandbox("", "", global)))
		return nil
	}

	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}
	p, err := config.LoadProject(projectPath)
	if err != nil || p == nil {
		return fmt.Errorf("failed to load project configuration")
	}

	if len(args) == 1 {
		v := args[0]
		mgr := project.NewManager()
		pwe, uerr := mgr.UpdateProject(project.UpdateOptions{ProjectID: p.ProjectID, Sandbox: &v})
		if uerr != nil {
			return uerr
		}
		p = pwe.Project
		fmt.Println(styleSuccess.Render("Project sandbox setting updated."))
	}

	globalLabel := describeSandbox(models.ResolveSandbox("", "", global))
	if models.NormalizeProjectSandbox(p.Sandbox) == "" {
		fmt.Printf("Project sandbox: follows the global setting (%s)\n", globalLabel)
	} else {
		fmt.Printf("Project sandbox: %s (overrides the global setting, which is %s)\n",
			describeSandbox(models.ResolveSandbox("", p.Sandbox, global)), globalLabel)
	}
	return nil
}

// describeSandbox renders a resolved backend for people.
func describeSandbox(resolved string) string {
	switch resolved {
	case models.SandboxSettingNone:
		return "off"
	case models.SandboxSettingAuto:
		return "on"
	default:
		return "on (" + resolved + ")"
	}
}
