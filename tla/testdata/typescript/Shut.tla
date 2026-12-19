---- MODULE Shut ----
\* The abstract contract of door-refines-shut.tla.ts: the door never opens.
VARIABLE open
Init == open = FALSE
Next == UNCHANGED open
Spec == Init /\ [][Next]_open
====
