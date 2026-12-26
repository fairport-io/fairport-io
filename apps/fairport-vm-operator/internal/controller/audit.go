package controller

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	core "k8s.io/api/core/v1"
	kerr "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const auditLabel = "fairport.ai/sanitization"

var systemID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

// Keep the same history across Node replacements and bare-metal reimages.
func (a *run) recordWipe(n *core.Node, raw *core.PersistentVolumeClaim) error {
	id := strings.ToLower(n.Status.NodeInfo.SystemUUID)
	if !systemID.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" || id == "ffffffff-ffff-ffff-ffff-ffffffffffff" {
		return fmt.Errorf("missing or invalid host system UUID")
	}
	cm := &core.ConfigMap{}
	cm.Namespace, cm.Name = a.Namespace, "sanitization-"+id
	err := a.Get(a.ctx, client.ObjectKeyFromObject(cm), cm)
	event := "vm-" + a.s.DiskID
	var history []map[string]any
	if kerr.IsNotFound(err) {
		cm.Labels = map[string]string{auditLabel: "true"}
		cm.Data = map[string]string{}
	} else if err != nil {
		return err
	} else {
		if cm.Labels[auditLabel] != "true" || len(cm.OwnerReferences) != 0 || cm.DeletionTimestamp != nil ||
			json.Unmarshal([]byte(cm.Data["history.json"]), &history) != nil || len(history) < 1 || len(history) > 2 {
			return fmt.Errorf("invalid sanitization history %s", cm.Name)
		}
		for _, entry := range history {
			key, _ := entry["id"].(string)
			if key == "" || entry["verified"] != true {
				return fmt.Errorf("invalid sanitization record in %s", cm.Name)
			}
			if key == event {
				if entry["vmUID"] != string(a.v.UID) || entry["claimUID"] != string(raw.UID) {
					return fmt.Errorf("conflicting sanitization record in %s", cm.Name)
				}
				return nil
			}
		}
	}
	entry := map[string]any{
		"id": event, "timestamp": time.Now().UTC().Format(time.RFC3339), "type": "vm",
		"method": "luks2-overwrite-verify", "verified": true, "host": n.Name,
		"vmUID": string(a.v.UID), "claimUID": string(raw.UID), "keyUID": a.s.KeyUID,
	}
	data, err := json.Marshal(append([]map[string]any{entry}, history[:min(1, len(history))]...))
	if err != nil {
		return err
	}
	cm.Data["history.json"] = string(data)
	if cm.ResourceVersion == "" {
		return a.Create(a.ctx, cm)
	}
	// A conflicting writer makes reconciliation retry before the claim is released.
	return a.Update(a.ctx, cm)
}
