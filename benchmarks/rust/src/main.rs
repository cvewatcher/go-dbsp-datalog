// Runs a Datalog program, given as data, on differential dataflow, as DDlog generated: an
// arrangement by relation and key, shared by the rules, and an iterative scope by cluster.
use differential_dataflow::{
    input::InputSession,
    lattice::Lattice,
    operators::arrange::{Arranged, TraceAgent},
    operators::iterate::Variable,
    trace::implementations::ValSpine,
    trace::wrappers::enter::TraceEnter,
    VecCollection,
};
use std::{
    cell::RefCell,
    collections::{HashMap, HashSet},
    fs::{read_to_string, File},
    io::{BufRead, BufReader},
    rc::Rc,
    sync::atomic::Ordering::Relaxed,
};
use timely::{order::Product, progress::timestamp::Refines, progress::Timestamp};
mod meter;
use meter::Meter;

type Tup = [u32; 4];
type Row = [u32; 8];

#[derive(Clone, Copy, Debug)]
struct Lit {
    rel: usize,
    neg: bool,
    n: usize,
    a: [i64; 4], // a variable, or -1-constant
}
#[derive(Clone, Debug)]
struct Rule {
    head: Lit,
    body: Vec<Lit>,
}
// Which argument of the relation is at each place of the key, and the constants of the literal.
#[derive(Clone, Copy, Debug, PartialEq, Eq, Hash)]
struct Key {
    rel: usize,
    from: [i8; 4],
    consts: Tup,
    cm: u8,
}
#[derive(Clone, Debug)]
struct StepP {
    lit: Lit,
    right: Key,
    left: Option<Key>, // when the left is a relation
    key: [i64; 4],     // variable at each place of the key, or -1
    live: u16,
}
#[derive(Clone, Debug)]
struct Plan {
    head: Lit,
    first: Lit,
    steps: Vec<StepP>,
}

fn vars(l: &Lit) -> u16 {
    (0..l.n).filter(|&i| l.a[i] >= 0).fold(0, |b, i| b | 1 << l.a[i])
}
fn consts(l: &Lit) -> (Tup, u8) {
    let (mut t, mut m) = ([0; 4], 0);
    for i in 0..l.n {
        if l.a[i] < 0 {
            t[i] = (-l.a[i] - 1) as u32;
            m |= 1 << i;
        }
    }
    (t, m)
}
fn plan(r: &Rule) -> Plan {
    let mut left = r.body.clone();
    let first = left.remove(left.iter().position(|l| !l.neg).unwrap());
    let mut b = vars(&first);
    let mut steps: Vec<StepP> = vec![];
    while !left.is_empty() {
        let (mut at, mut bn) = (0, -1);
        for (i, l) in left.iter().enumerate() {
            let mut n = (0..l.n).filter(|&i| l.a[i] < 0 || b >> l.a[i] & 1 == 1).count() as i32;
            if l.neg {
                if n < l.n as i32 {
                    continue;
                }
                n = 9;
            }
            if n > bn {
                (at, bn) = (i, n);
            }
        }
        let l = left.remove(at);
        let live = left.iter().fold(vars(&r.head), |b, l| b | vars(l));
        let (c, cm) = consts(&l);
        let (mut from, mut key) = ([-1i8; 4], [-1i64; 4]);
        for i in 0..l.n {
            if l.a[i] >= 0 && b >> l.a[i] & 1 == 1 {
                (from[i], key[i]) = (i as i8, l.a[i]);
            }
        }
        let mut lk = None;
        if steps.is_empty() {
            let (c, cm) = consts(&first);
            let mut f = [-1i8; 4];
            for i in 0..4 {
                if key[i] >= 0 {
                    f[i] = (0..first.n).position(|j| first.a[j] == key[i]).unwrap() as i8;
                }
            }
            lk = Some(Key { rel: first.rel, from: f, consts: c, cm });
        }
        steps.push(StepP { lit: l, right: Key { rel: l.rel, from, consts: c, cm }, left: lk, key, live });
        b |= vars(&l);
    }
    Plan { head: r.head, first, steps }
}

type Out<'s, T> = Arranged<'s, TraceEnter<TraceAgent<ValSpine<Tup, Tup, u64, isize>>, T>>;
type In<'s, T> = Arranged<'s, TraceAgent<ValSpine<Tup, Tup, T, isize>>>;

fn restrict<'s, T: Timestamp + Lattice>(c: VecCollection<'s, T, Tup, isize>, k: Tup, cm: u8) -> VecCollection<'s, T, Tup, isize> {
    if cm == 0 {
        return c;
    }
    c.filter(move |t| (0..4).all(|i| cm >> i & 1 == 0 || t[i] == k[i]))
}
fn arrange<'s, T: Timestamp + Lattice + Ord>(rels: &[Option<VecCollection<'s, T, Tup, isize>>], k: Key) -> In<'s, T> {
    let from = k.from;
    restrict(rels[k.rel].clone().unwrap(), k.consts, k.cm)
        .map(move |t| {
            let mut o = [0; 4];
            for i in 0..4 {
                if from[i] >= 0 {
                    o[i] = t[from[i] as usize]
                }
            }
            (o, t)
        })
        .arrange_by_key()
}
fn load(l: &Lit, live: u16, t: &Tup) -> Row {
    let mut x = [0; 8];
    for i in 0..l.n {
        if l.a[i] >= 0 && live >> l.a[i] & 1 == 1 {
            x[l.a[i] as usize] = t[i]
        }
    }
    x
}
fn fill(l: &Lit, live: u16, mut x: Row, t: &Tup) -> Row {
    if !l.neg {
        for i in 0..l.n {
            if l.a[i] >= 0 {
                x[l.a[i] as usize] = t[i]
            }
        }
    }
    for a in 0..8 {
        if live >> a & 1 == 0 {
            x[a] = 0
        }
    }
    x
}

macro_rules! join {
    ($left:expr, $k:expr, $outer:expr, $ix:expr, $rels:expr, $f:expr) => {
        match $outer.get(&$k) {
            Some(r) => $left.join_core(r.clone(), $f),
            None => {
                let r = $ix.entry($k).or_insert_with(|| arrange($rels, $k)).clone();
                $left.join_core(r, $f)
            }
        }
    };
}

fn body<'s, T: Timestamp + Lattice + Ord + Refines<u64>>(
    p: &Plan,
    rels: &[Option<VecCollection<'s, T, Tup, isize>>],
    outer: &HashMap<Key, Out<'s, T>>,
    ix: &mut HashMap<Key, In<'s, T>>,
) -> VecCollection<'s, T, Tup, isize> {
    let (first, (c, cm)) = (p.first, consts(&p.first));
    let rows = |live: u16| restrict(rels[first.rel].clone().unwrap(), c, cm).map(move |t| load(&first, live, &t));
    let mut s: Option<VecCollection<'s, T, Row, isize>> = None;
    for st in &p.steps {
        let (l, live, key) = (st.lit, st.live, st.key);
        if l.neg && s.is_none() {
            s = Some(rows(live | vars(&l)));
        }
        let r = if s.is_none() {
            let f = move |_: &Tup, t: &Tup, u: &Tup| Some(fill(&l, live, load(&first, 0xffff, t), u));
            let lk = st.left.unwrap();
            match outer.get(&lk).cloned() {
                Some(left) => join!(left, st.right, outer, ix, rels, f),
                None => {
                    let left = ix.entry(lk).or_insert_with(|| arrange(rels, lk)).clone();
                    join!(left, st.right, outer, ix, rels, f)
                }
            }
        } else {
            let now = s.clone().unwrap();
            let left = now
                .clone()
                .map(move |x| {
                    let mut k = [0; 4];
                    for i in 0..4 {
                        if key[i] >= 0 {
                            k[i] = x[key[i] as usize]
                        }
                    }
                    (k, x)
                })
                .arrange_by_key();
            let f = move |_: &Tup, x: &Row, u: &Tup| Some(fill(&l, live, *x, u));
            let j = join!(left, st.right, outer, ix, rels, f);
            if l.neg {
                now.map(move |x| fill(&l, live, x, &[0; 4])).concat(j.negate())
            } else {
                j
            }
        };
        s = Some(r);
    }
    let h = p.head;
    let s = s.unwrap_or_else(|| rows(vars(&h)));
    s.map(move |x| {
        let mut t = [0; 4];
        for i in 0..h.n {
            t[i] = if h.a[i] < 0 { (-h.a[i] - 1) as u32 } else { x[h.a[i] as usize] }
        }
        t
    })
}

struct Program {
    cluster: Vec<i64>,
    out: Vec<bool>,
    n: usize,
    rules: Vec<Rule>,
}
fn program(path: &str) -> Program {
    let mut p = Program { cluster: vec![], out: vec![], n: 0, rules: vec![] };
    for line in read_to_string(path).unwrap().lines() {
        let mut parts = line.split(';').map(|x| x.split_whitespace().map(|y| y.parse::<i64>().unwrap()).collect::<Vec<_>>());
        let head = parts.next().unwrap();
        let lit = |v: Vec<i64>| {
            let mut a = [0; 4];
            a[..v.len() - 2].copy_from_slice(&v[2..]);
            Lit { rel: v[0] as usize, neg: v[1] == 1, n: v.len() - 2, a }
        };
        let body: Vec<Lit> = parts.map(lit).collect();
        if body.is_empty() {
            p.cluster.push(head[0]);
            p.out.push(head[1] == 1);
            p.n = p.n.max((head[0] + 1) as usize);
        } else {
            p.rules.push(Rule { head: lit(head), body });
        }
    }
    p
}

fn main() {
    let args: Vec<String> = std::env::args().collect();
    let p = program(&args[1]);
    let mut steps: Vec<(String, Vec<(usize, Tup, isize)>)> = vec![];
    for line in BufReader::new(File::open(&args[2]).unwrap()).lines() {
        let line = line.unwrap();
        let f: Vec<&str> = line.split(' ').collect();
        if f[0] == "E" {
            steps.push((f[1].to_string(), vec![]));
        } else {
            let v: Vec<i64> = f.iter().map(|x| x.parse().unwrap()).collect();
            steps.last_mut().unwrap().1.push((v[0] as usize, [v[1] as u32, v[2] as u32, v[3] as u32, v[4] as u32], v[5] as isize));
        }
    }
    let before = meter::held();
    let resident = status("VmRSS:");
    let _ = std::fs::write("/proc/self/clear_refs", "5"); // the peak is counted from here
    let plans: Vec<Plan> = p.rules.iter().map(plan).collect();
    timely::execute_directly(move |worker| {
        let out = Rc::new(RefCell::new(HashMap::<(usize, Tup), isize>::new()));
        let n = p.cluster.len();
        let mut inputs: Vec<InputSession<u64, Tup, isize>> = (0..n).map(|_| InputSession::new()).collect();
        let sink = out.clone();
        let probe = worker.dataflow::<u64, _, _>(|scope| {
            let mut rels: Vec<Option<VecCollection<u64, Tup, isize>>> = vec![None; n];
            for r in 0..n {
                if p.cluster[r] < 0 {
                    rels[r] = Some(inputs[r].to_collection(scope));
                }
            }
            let mut ix = HashMap::new();
            let none = HashMap::new();
            for c in 0..p.n {
                let members: Vec<usize> = (0..n).filter(|&r| p.cluster[r] == c as i64).collect();
                let of: Vec<&Plan> = plans.iter().filter(|q| members.contains(&q.head.rel)).collect();
                let inside = |r: usize| p.cluster[r] == c as i64;
                let recursive = of.iter().any(|q| inside(q.first.rel) || q.steps.iter().any(|s| inside(s.lit.rel)));
                if !recursive {
                    for &r in &members {
                        let all: Vec<_> = of.iter().filter(|q| q.head.rel == r).map(|q| body(q, &rels, &none, &mut ix)).collect();
                        let mut all = all.into_iter();
                        let first = all.next().unwrap();
                        rels[r] = Some(first.concatenate(all).distinct());
                    }
                    continue;
                }
                // what the rules of the loop read from outside
                let mut keys = HashSet::new();
                for q in &of {
                    for s in &q.steps {
                        for k in [Some(s.right), s.left].into_iter().flatten() {
                            if !inside(k.rel) {
                                keys.insert(k);
                            }
                        }
                    }
                }
                for k in &keys {
                    ix.entry(*k).or_insert_with(|| arrange(&rels, *k));
                }
                let results = scope.iterative::<u64, _, _>(|inner| {
                    let outer: HashMap<Key, _> = keys.iter().map(|k| (*k, ix[k].clone().enter(inner))).collect();
                    let mut now: Vec<Option<VecCollection<Product<u64, u64>, Tup, isize>>> = rels.iter().map(|r| r.clone().map(|r| r.enter(inner))).collect();
                    let mut set = vec![];
                    for &r in &members {
                        let (v, c) = Variable::new(inner, Product::new(Default::default(), 1));
                        now[r] = Some(c);
                        set.push(v);
                    }
                    let mut ix = HashMap::new();
                    let mut results = vec![];
                    for (&r, v) in members.iter().zip(set) {
                        let mut all = of.iter().filter(|q| q.head.rel == r).map(|q| body(q, &now, &outer, &mut ix)).collect::<Vec<_>>().into_iter();
                        let first = all.next().unwrap();
                        let d = first.concatenate(all).distinct();
                        v.set(d.clone());
                        results.push(d.leave(scope));
                    }
                    results
                });
                for (&r, s) in members.iter().zip(results) {
                    rels[r] = Some(s);
                }
            }
            let mut all = (0..n).filter(|&r| p.out[r]).map(|r| rels[r].clone().unwrap().map(move |t| (r, t))).collect::<Vec<_>>().into_iter();
            let first = all.next().unwrap();
            let (probe, _) = first
                .concatenate(all)
                .inspect(move |(r, _, w)| *sink.borrow_mut().entry(*r).or_insert(0) += *w)
                .probe();
            probe
        });
        let (mut size, mut digest) = (0i64, 0u64); // of what is held
        for (i, (event, changes)) in steps.into_iter().enumerate() {
            let start = Meter::start();
            for (r, t, w) in changes {
                inputs[r].update(t, w);
            }
            let next = i as u64 + 1;
            for r in 0..n {
                inputs[r].advance_to(next);
                inputs[r].flush();
            }
            worker.step_while(|| probe.less_than(&next));
            let cost = start.stop();
            for ((r, t), w) in out.borrow_mut().drain() {
                if w != 0 {
                    size += w as i64;
                    digest = digest.wrapping_add(mix(r as u64, t).wrapping_mul(w as u64));
                }
            }
            out.borrow_mut().shrink_to_fit(); // what a large step took is not held
            println!("{event} {} {} {} {size} {digest:016x}", cost.elapsed.as_nanos(), cost.bytes, cost.allocations);
        }
    });
    println!("held {}", meter::HELD.load(Relaxed) - before);
    println!("peak {}", (status("VmHWM:") - resident) * 1024);
}
fn status(key: &str) -> u64 {
    let s = read_to_string("/proc/self/status").unwrap();
    s.lines().find(|l| l.starts_with(key)).unwrap().split_whitespace().nth(1).unwrap().parse().unwrap()
}
fn mix(r: u64, t: Tup) -> u64 {
    let mut z = r.wrapping_mul(0xD6E8FEB86659FD93);
    for x in t {
        z = (z ^ x as u64).wrapping_add(0x9E3779B97F4A7C15);
        z = (z ^ (z >> 30)).wrapping_mul(0xBF58476D1CE4E5B9);
        z = (z ^ (z >> 27)).wrapping_mul(0x94D049BB133111EB);
        z ^= z >> 31;
    }
    z
}
