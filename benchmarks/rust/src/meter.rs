// Counts what the engines allocate, as the runtime of Go does for the others.
use std::{
    alloc::{GlobalAlloc, Layout, System},
    sync::atomic::{AtomicU64, Ordering::Relaxed},
    time::{Duration, Instant},
};

struct Counting;

#[global_allocator]
static ALLOCATOR: Counting = Counting;

static BYTES: AtomicU64 = AtomicU64::new(0);
static ALLOCATIONS: AtomicU64 = AtomicU64::new(0);
static FREED: AtomicU64 = AtomicU64::new(0);

fn count(bytes: usize) {
    BYTES.fetch_add(bytes as u64, Relaxed);
    ALLOCATIONS.fetch_add(1, Relaxed);
}

unsafe impl GlobalAlloc for Counting {
    unsafe fn alloc(&self, layout: Layout) -> *mut u8 {
        count(layout.size());
        System.alloc(layout)
    }
    unsafe fn alloc_zeroed(&self, layout: Layout) -> *mut u8 {
        count(layout.size());
        System.alloc_zeroed(layout)
    }
    unsafe fn dealloc(&self, p: *mut u8, layout: Layout) {
        FREED.fetch_add(layout.size() as u64, Relaxed);
        System.dealloc(p, layout)
    }
    // A slice that grows in Go is a new allocation: so it is here.
    unsafe fn realloc(&self, p: *mut u8, layout: Layout, size: usize) -> *mut u8 {
        count(size);
        FREED.fetch_add(layout.size() as u64, Relaxed);
        System.realloc(p, layout, size)
    }
}

pub fn held() -> u64 {
    BYTES.load(Relaxed) - FREED.load(Relaxed)
}

// What the program holds at the end of the last step: its changes are dropped by
// then, and the engine is not.
pub static HELD: AtomicU64 = AtomicU64::new(0);

pub struct Meter {
    start: Instant,
    bytes: u64,
    allocations: u64,
}

pub struct Cost {
    pub elapsed: Duration,
    pub bytes: u64,
    pub allocations: u64,
}

impl Meter {
    pub fn start() -> Meter {
        Meter {
            bytes: BYTES.load(Relaxed),
            allocations: ALLOCATIONS.load(Relaxed),
            start: Instant::now(),
        }
    }
    pub fn stop(&self) -> Cost {
        let elapsed = self.start.elapsed();
        HELD.store(held(), Relaxed);
        Cost {
            elapsed,
            bytes: BYTES.load(Relaxed) - self.bytes,
            allocations: ALLOCATIONS.load(Relaxed) - self.allocations,
        }
    }
}
