// intrusive_run_queue: 1024 tasks with embedded doubly-linked priority list.
#include "../bench.hpp"

#include <array>

namespace {

constexpr uint64_t kN = 10000000;
constexpr std::size_t kTasks = 1024;

struct Task {
    Task *next = nullptr;
    Task *prev = nullptr;
    uint64_t prio = 0;
    uint32_t id = 0;
};

class RunQueue {
public:
    Task *pop() noexcept {
        Task *t = head_;
        if (!t) return nullptr;
        head_ = t->next;
        if (head_) {
            head_->prev = nullptr;
        } else {
            tail_ = nullptr;
        }
        t->next = t->prev = nullptr;
        --len_;
        return t;
    }

    void insert(Task *t) noexcept {
        Task *p = tail_;
        while (p && p->prio > t->prio) p = p->prev;
        t->prev = p;
        if (p) {
            t->next = p->next;
            p->next = t;
        } else {
            t->next = head_;
            head_ = t;
        }
        if (t->next) {
            t->next->prev = t;
        } else {
            tail_ = t;
        }
        ++len_;
    }

    Task *head() const noexcept { return head_; }
    std::size_t len() const noexcept { return len_; }

private:
    Task *head_ = nullptr;
    Task *tail_ = nullptr;
    std::size_t len_ = 0;
};

}  // namespace

int main() {
    std::array<Task, kTasks> tasks{};
    RunQueue q;
    for (uint32_t i = 0; i < kTasks; ++i) {
        tasks[i].id = i;
        tasks[i].prio = i;
        q.insert(&tasks[i]);
    }
    bench::Sampler s(kN);
    uint64_t checksum = 0;
    bench::Lcg lcg;

    const uint64_t start = bench::now_ns();
    for (uint64_t i = 0; i < kN; ++i) {
        const uint64_t delta = 1024 + (lcg.next() >> 58);
        const bool w = s.want(i);
        if (w) s.begin();
        Task *t = q.pop();
        if (!t) std::abort();
        t->prio += delta;
        q.insert(t);
        if (w) s.end();
        checksum += t->id ^ t->prio;
    }
    const uint64_t ns = bench::now_ns() - start;

    if (q.len() != kTasks) std::abort();
    uint64_t k = 0;
    for (Task *t = q.head(); t != nullptr; t = t->next, ++k) {
        checksum += (k + 1) * (static_cast<uint64_t>(t->id) + 1);
    }
    if (k != kTasks) std::abort();
    s.report(kN, ns, checksum);
    return 0;
}
