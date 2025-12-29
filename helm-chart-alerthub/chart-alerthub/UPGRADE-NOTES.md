# Upgrade Notes

## v2.8.0 to v2.9.0

* The '/secret' is removed from the Vault secret path, now we must configure the path exactly as we want it to be deployed.

```diff
-      key: {{ .Values.global.clusterName }}/{{ .Values.global.externalSecrets.vault.dataPath }}/secret
+      key: {{ .Values.global.externalSecrets.vault.dataPath }}
```