package agent

import (
	"crypto/sha256"
	"fmt"
	"path"
	"strings"
)

func ParseRemoteInventory(catalog []Descriptor, data string) ([]Inventory, map[string]Instance) {
	instances := make(map[string]Instance)
	for _, line := range strings.Split(data, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 6 || fields[0] != "OHTTY_AGENT" || !path.IsAbs(fields[2]) || !path.IsAbs(fields[3]) ||
			strings.ContainsAny(fields[2]+fields[3], "\x00\r") {
			continue
		}
		instances[fields[1]] = Instance{AgentID: ID(fields[1]), Path: fields[2], RealPath: fields[3],
			Version: semanticVersion.FindString(fields[4]), Source: installSource(fields[3]),
			Fingerprint: fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(fields[2:], "\x00"))))}
		if fields[5] != "" && fields[5] != "unknown" {
			instance := instances[fields[1]]
			instance.VersionKey = versionFingerprint(instance.RealPath, fields[5])
			instances[fields[1]] = instance
		}
	}
	inventory := make([]Inventory, 0, len(catalog))
	for _, item := range catalog {
		instance := instances[string(item.ID)]
		state := "missing"
		if instance.Path != "" {
			state = "login-only"
		}
		inventory = append(inventory, Inventory{Tool: item, Login: instance, Status: state})
	}
	return inventory, instances
}
