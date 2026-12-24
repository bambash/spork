# D1697: A shorter wait after memory ran out

Date: 2026-12-24

## Decision

Changes D42 for one failure class. The fleet remembers a failed load on demand of the class
`out_of_memory` for 5 minutes, not 15. The rest of D42 stays: the key, the return of the model that
the swap unloaded, and a load from the workbench that always tries. Every other class keeps 15
minutes.

The rule covers RAM, GPU memory, locked RAM, and commit, for every engine. It reads no memory number.

For one model and recipe, at least 5 minutes pass between a failed load on demand and the next load
on demand, and at most 3 loads on demand start in any 15 minutes. A load from the workbench always
tries, and its failure does not set the mark again.

While the record holds, the refusal of this class has a `Retry-After` with the seconds that are left,
and its message gives the same number.

## Why

Another program can hold the memory. When a person closes it, the model files, the engine copy, and
the launch settings stay the same, so D42 refused requests for the rest of the 15 minutes. A client
of the gateway cannot start a load in the workbench.

A failed try unloads the model that works, and that model then loads again. A 55 GiB pack loads in
about 19 s on an RTX Spark, so one try costs about 40 s of service (an estimate from that load time,
not a measurement). At one try in 5 minutes, that is about 12 percent of the time in the worst case.

## Rejected

- **A try when the free memory has risen.** The engine gives its memory back when it ends, and the
  old model then takes memory again, so the number changes with no change in other programs. The
  number can be missing, the commit is not known on most Linux systems, and WSL2 shows the memory of
  its virtual machine. The rule would still need a smallest time between two loads.
- **2 minutes.** A client that retries in a loop would take the loaded model away for about a quarter
  of the time.
- **Only the cause `ram_ran_out`.** Another program can hold GPU memory too, and only one engine
  adapter knows the cause.
- **A `Retry-After` for every remembered failure.** The other classes fail again until something
  changes, so a time would promise too much.
