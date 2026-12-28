Decl runs(Service, Library).
Decl calls(Library, Library).
Decl vulnerable(Vulnerability, Library).
Decl answered(Service, Vulnerability).

uses(S, L) :- runs(S, L).
uses(S, M) :- uses(S, L), calls(L, M).
exploitable(S, V) :- uses(S, L), vulnerable(V, L), !answered(S, V).
