// SPDX-FileCopyrightText: 2026 Olivares AI
// SPDX-License-Identifier: AGPL-3.0-only
// Additional terms under AGPL-3.0-only section 7(a) disclaim warranty and limit liability: see DISCLAIMER.md at the repository root.

package main

import "github.com/olivaresai/olivares/core/runtime"

// C2 item 1 (ARCH, 2026-10-01): one job table owned per module, instead of
// thirteen if-nil-register blocks inline in boot. The gate is structural —
// a job runs only while its module runs on this node — and the table is the one
// place that lists every periodic job the engine has.

// moduleJob is one periodic job of a module: its profile gate (an empty module
// always schedules) and the registration block that used to sit inline in boot.
type moduleJob struct {
	// module is the profile namespace the job belongs to. Empty means a core
	// job that always schedules (the audit archival, and anything else the
	// profile does not turn off).
	module string
	// name is the scheduler's job name, for logs and tests.
	name string
	// schedule performs the constructor's nil-check and registration exactly
	// the way the inline block did, including its warn text.
	schedule func()
}

// scheduleModuleJobs runs every job's registration once, in table order, whatever
// the boot profile: the runtime only takes jobs before it starts, and a module can
// be turned on later. The jobs an entry registers for a module then run only while
// the live profile runs that module, so turning the module on starts them with no
// restart and turning it off pauses them. It returns the module of each job it
// registered for one.
func scheduleModuleJobs(rt *runtime.Runtime, live *liveModuleProfile, jobs []moduleJob) map[string]string {
	owner := map[string]string{}
	for _, j := range jobs {
		seen := map[string]bool{}
		for _, name := range rt.JobNames() {
			seen[name] = true
		}
		j.schedule()
		for _, name := range rt.JobNames() {
			if !seen[name] && j.module != "" {
				owner[name] = j.module
			}
		}
	}
	rt.SetJobGate(func(name string) bool {
		module, owned := owner[name]
		return !owned || live.Active(module)
	})
	return owner
}
