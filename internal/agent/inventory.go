package agent

import (
	"runtime"
	"sync"
)

// InventoryWorkers uses a shared queue so the next probe starts as soon as any worker is free.
func InventoryWorkers(count, limit int, probe func(int)) {
	tasks := make(chan int)
	var workers sync.WaitGroup
	for range min(count, limit) {
		workers.Go(func() {
			for index := range tasks {
				probe(index)
			}
		})
	}
	for index := range count {
		tasks <- index
	}
	close(tasks)
	workers.Wait()
}

func InventoryParallelism() int { return max(2, 2*runtime.GOMAXPROCS(0)) }

// InventoryVersions probes each executable identity at most once during the scan
// and returns the successful version lookups for the next scan.
func InventoryVersions(items []Inventory, previous map[string]string, parallelism int, read func(Instance) (string, bool)) map[string]string {
	key := func(instance Instance) string {
		if instance.VersionKey != "" {
			return instance.VersionKey
		}
		return instance.Path
	}
	byKey := make(map[string]int)
	var tasks []Instance
	var versions []string
	var cacheable []bool
	for i := range items {
		for _, instance := range [...]Instance{items[i].GUI, items[i].Login} {
			if instance.Path == "" {
				continue
			}
			identity := key(instance)
			if _, exists := byKey[identity]; exists {
				continue
			}
			byKey[identity] = len(tasks)
			tasks = append(tasks, instance)
			versions = append(versions, "")
			cacheable = append(cacheable, false)
		}
	}
	InventoryWorkers(len(tasks), parallelism, func(i int) {
		instance := tasks[i]
		if version, ok := previous[instance.VersionKey]; ok && instance.VersionKey != "" {
			versions[i], cacheable[i] = version, true
		} else {
			versions[i], cacheable[i] = read(instance)
		}
	})
	next := make(map[string]string)
	for i, instance := range tasks {
		if cacheable[i] && instance.VersionKey != "" {
			next[instance.VersionKey] = versions[i]
		}
	}
	for i := range items {
		if item := &items[i]; item.GUI.Path != "" {
			item.GUI.Version = versions[byKey[key(item.GUI)]]
		}
		if item := &items[i]; item.Login.Path != "" {
			item.Login.Version = versions[byKey[key(item.Login)]]
		}
	}
	return next
}
