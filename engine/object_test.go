package engine

import "testing"

func TestObjectKindStableKeys(t *testing.T) {
	// 缓存用整数 key 落盘：已有三个值不能动，新类型只能追加。
	if ObjectTable != 0 || ObjectView != 1 || ObjectIndex != 2 || ObjectTrigger != 3 {
		t.Fatalf("object kind values changed: %d %d %d %d", ObjectTable, ObjectView, ObjectIndex, ObjectTrigger)
	}
	kinds := []ObjectKind{
		ObjectTable, ObjectView, ObjectIndex, ObjectTrigger,
		ObjectFunction, ObjectProcedure, ObjectSequence, ObjectEvent,
		ObjectMaterializedView, ObjectDictionary,
	}
	seen := map[string]bool{}
	for _, k := range kinds {
		key := k.String()
		if key == "" || seen[key] {
			t.Fatalf("object kind key empty or duplicated: %q", key)
		}
		seen[key] = true
	}
}
