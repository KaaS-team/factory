# Staged workflows

Cloud sessions cannot push `.github/workflows/**`. Put the intended workflow here under the same file name; a person copies it into `.github/workflows` and deletes the copy here.

`go run ./tools/cidrift` prints each staged file that differs from its live copy with the diff lines, so the lander moves only the staged change. The gate runs it with `-strict`, which fails when:

- a staged file has no live copy and no `# cidrift: new` line, or
- a staged file matches its live copy: it was moved live and this copy was left behind.

`factory doctor` warns on the same drift.
