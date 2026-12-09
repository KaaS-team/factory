# First run: from an issue to a pull request

This walkthrough takes one GitHub issue through the factory once, with the commands a new team
runs. `factory <command> --help` prints every flag.

1. Write `.factory/factory.yaml` from a tier preset. Without `--yes` this opens an interactive form;
   `--yes` needs `--tier` and `--tracker`.

   ```
   factory init --tier solo --tracker github --yes
   ```

2. Check the tools and settings the factory needs. Every row should read `pass`.

   ```
   factory doctor
   ```

3. Audit the repo and see what the factory would fix, without dispatching anything.

   ```
   factory first-run --dry-run
   ```

4. File an issue and add the `factory:ready` label. The GitHub tracker lists open issues with that
   label, oldest first.

5. Start the loop. `--slots` sets how many tickets run in parallel.

   ```
   factory run --slots 1
   ```

6. Follow the run from another terminal. `factory status` shows one row per slot, and
   `factory logs` prints what a ticket's session is doing; `--follow` keeps polling until it ends.

   ```
   factory status
   factory logs <ticket> --follow
   ```

7. List what needs a person: approvals, refusals, stops and missing proof.

   ```
   factory attention
   ```

8. Queue another attempt for a ticket, or cancel its running session.

   ```
   factory retry <ticket>
   factory cancel <ticket>
   ```
