## MODIFIED Requirements

### Requirement: deleted files and directories leave the index

When a file or directory is removed or renamed inside a watched collection,
the system SHALL delete, within one debounce cycle: the exact file document,
its synthetic symbol documents (`<file>?symbol=…`), every document beneath a
removed directory, their chunks, and the graph rows (`graph_edges`,
`function_flowcharts`) of the affected files in both stored source_file forms.

#### Scenario: directory removed while server runs

- **WHEN** a directory inside a watched collection is removed (`rm -rf`)
- **THEN** all documents, chunks, symbol documents, and graph rows beneath it
  are deleted within one debounce cycle, and unrelated documents survive

#### Scenario: single file removed

- **WHEN** a file is removed or renamed
- **THEN** its document, its synthetic symbol documents, its chunks, and its
  graph rows are deleted, and sibling files with matching name prefixes
  (e.g. `foo` vs `foo2`) are unaffected

### Requirement: scan-time reconciliation of missing files

After a complete, error-free walk of a collection, the system SHALL delete
documents whose backing file does not exist on disk (`os.Stat` ENOENT),
including files deleted while the server was stopped.

#### Scenario: file deleted while server stopped

- **WHEN** a file is deleted while the server is not running and the server
  then starts
- **THEN** the startup scan removes the file's document, symbol documents,
  chunks, and graph rows, while documents of existing files are untouched

#### Scenario: collection root missing or unmounted

- **WHEN** the collection root cannot be stat'ed or the walk errors
- **THEN** the sweep is disabled entirely and no document is deleted

#### Scenario: stat errors other than ENOENT

- **WHEN** os.Stat on a document's file fails with a permission or transient
  I/O error
- **THEN** the document is kept
