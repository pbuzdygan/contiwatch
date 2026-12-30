package server

import (
	"errors"
	"fmt"
)

var errStackProjectConflict = errors.New("Compose project name conflict")

func stackProjectKey(serverName, stackName string) string {
	return serverName + "/" + composeProjectName(stackName)
}

func stackProjectNames(stacks []stackSummary) map[string][]string {
	projects := make(map[string][]string, len(stacks))
	for _, stack := range stacks {
		project := composeProjectName(stack.Name)
		projects[project] = append(projects[project], stack.Name)
	}
	return projects
}

func checkStackProjectName(projectNames []string, name string, allowExisting bool) error {
	var conflict string
	for _, other := range projectNames {
		if name == other {
			if allowExisting {
				return nil
			}
			continue
		}
		if conflict == "" || other < conflict {
			conflict = other
		}
	}
	if conflict != "" {
		return fmt.Errorf("%w: %q and %q both use project %q on this server",
			errStackProjectConflict, name, conflict, composeProjectName(name))
	}
	return nil
}
