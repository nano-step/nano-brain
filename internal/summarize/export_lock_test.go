package summarize

import "testing"

func TestExportMutexIsWorkspaceScopedAndReleased(t *testing.T) {
	unlock, ok := acquireExportMutex("workspace-a", false)
	if !ok {
		t.Fatal("failed to acquire workspace lock")
	}
	if _, ok := acquireExportMutex("workspace-a", true); ok {
		t.Fatal("same workspace acquired while locked")
	}
	otherUnlock, ok := acquireExportMutex("workspace-b", true)
	if !ok {
		t.Fatal("different workspace was blocked")
	}
	otherUnlock()
	unlock()
	exportMutexes.Lock()
	defer exportMutexes.Unlock()
	if len(exportMutexes.byWorkspace) != 0 {
		t.Fatalf("workspace locks retained: %d", len(exportMutexes.byWorkspace))
	}
}
