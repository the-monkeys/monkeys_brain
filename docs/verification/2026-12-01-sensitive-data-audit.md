# PR credential audit — 1 December 2026

Scope: backend PR #453 at 186b532a5b07d865c6057df73e53e97ade813edf and
frontend PR #819 at f561a4c1f0bf0cb62ed8e62becb6a5beceda8d40, plus the
production-documentation correction committed with this report.

- Scanned added lines across all seven backend and six frontend PR commits,
  and the final blobs of 114 backend and 67 frontend changed files.
- Compared additions/new blob contents with 32 distinct known local credential
  values from the relevant runtime, private environment and QA fixture records.
- Checked private credential-file paths, private-key markers, GitHub/AWS/Slack
  token formats, literal JWTs, credential URLs and hard-coded secret assignments.
- Found zero known-secret matches and no added private .env, credential JSON,
  private-key, certificate bundle or database-dump files. .env.example contains
  placeholders and disabled/blank semantic configuration, not live credentials.
- Manually reviewed the seven pattern candidates. They are deliberately synthetic
  test keys, invalid URL/configuration inputs, database-error redaction fixtures,
  and a do-not-serialize assertion. No production or local runtime credentials
  were identified among them.
- Private QA credentials/logs, actual environment files and downloaded model
  weights remain outside the committed PR file lists. No secret values are
  reproduced in this report.

This is a scoped change/history audit using patterns and known-value comparison,
not a claim that every historical repository commit or every encoded/unknown
secret has been independently certified. No production credentials were used to
perform the audit. The production settings guide uses public model identifiers,
proposed resource names, and instructions to generate/store a private signing key;
it provides no usable signing secret.
