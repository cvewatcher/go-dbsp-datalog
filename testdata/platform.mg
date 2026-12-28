# A platform and its attacker: what runs where, what is vulnerable, who is allowed to do
# what, and how far one goes from a foothold. It is a model, made for tests.

Decl runs(Service, Library).
Decl calls(Library, Library).
Decl vulnerable(Vulnerability, Library).
Decl takeover(Vulnerability).             # gives its service away without other condition
Decl answered(Service, Vulnerability).    # the triage says that it is not exploitable
Decl connects(Service, Service).
Decl isolated(Service).
Decl allowed(Service, Service).           # despite the isolation
Decl mounts(Service, Account).
Decl unmounted(Service).
Decl member(Principal, Group).
Decl assigned(Principal, Role).
Decl denied(Principal, Role).
Decl manages(Role, Service).
Decl deputy(Service).                     # executes what it receives

Decl foothold(Principal).
Decl next(Round, Round).
Decl loss(Round, Principal).              # e.g. a restart
Decl abstain(Round, Kind, From, To).
Decl trigger(Round, From, To, Principal). # what is lost when this move is made

uses(S, L) :- runs(S, L).
uses(S, M) :- uses(S, L), calls(L, M).
present(S, V) :- uses(S, L), vulnerable(V, L).
exploitable(S, V) :- present(S, V), !answered(S, V).

reaches(S, T) :- connects(S, T), !isolated(T).
reaches(S, T) :- connects(S, T), allowed(S, T).

within(P, G) :- member(P, G).
within(P, H) :- within(P, G), member(G, H).
granted(P, R) :- assigned(P, R), !denied(P, R).
granted(P, R) :- within(P, G), assigned(G, R), !denied(P, R).

move(/exploit, S, T) :- reaches(S, T), exploitable(T, V), takeover(V).
move(/credential, S, A) :- mounts(S, A), !unmounted(S).
move(/role, P, R) :- granted(P, R).
move(/deputy, S, T) :- reaches(S, T), deputy(T).
move(/manage, R, S) :- manages(R, S).

acts(0, P) :- foothold(P).
lost(J, P) :- loss(J, P).
held(J, P) :- acts(J, P), !lost(J, P).
fired(J, M, P, Q) :- held(J, P), move(M, P, Q), !abstain(J, M, P, Q).
acts(K, P) :- held(J, P), next(J, K), J < K.
acts(K, Q) :- fired(J, _, _, Q), next(J, K), J < K.
lost(K, R) :- fired(J, _, P, Q), trigger(J, P, Q, R), next(J, K), J < K.
