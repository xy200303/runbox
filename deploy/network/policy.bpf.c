// SPDX-License-Identifier: GPL-2.0
// Attached only to the delegated subtree containing workspace processes.
// The service sockets, including HTTP file transfers, are outside this tree.
#include <linux/bpf.h>
#include <bpf/bpf_helpers.h>

struct rule {
    __u64 ingress, egress;
    __u32 mode, padding;
};
struct flow {
    __u64 accepted, rejected, throttled, credit, last_ns;
};
struct counters {
    struct bpf_spin_lock lock;
    __u32 padding;
    struct flow in, out;
};
struct prefix {
    __u32 bits;
    __u8 address[16];
};

struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 100001);
    __uint(map_flags, BPF_F_NO_PREALLOC);
    __type(key, __u64);
    __type(value, struct rule);
} rules SEC(".maps");

struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 100001);
    __uint(map_flags, BPF_F_NO_PREALLOC);
    __type(key, __u64);
    __type(value, struct counters);
} totals SEC(".maps");

#define PREFIX_MAP(name) struct { \
    __uint(type, BPF_MAP_TYPE_LPM_TRIE); \
    __uint(max_entries, 4096); \
    __uint(map_flags, BPF_F_NO_PREALLOC); \
    __type(key, struct prefix); \
    __type(value, __u32); \
} name SEC(".maps")
PREFIX_MAP(protected_ips);
PREFIX_MAP(allowlist);
PREFIX_MAP(public_ips);

// Key IPv4 traffic as IPv4-mapped IPv6 so that both forms resolve to
// identical rules. Match the remote address in both directions.
static __always_inline int permitted(struct __sk_buff *skb, __u32 mode, int outgoing)
{
    struct prefix remote = { .bits = 128 };
    __u8 version;
    if (mode == 1 || bpf_skb_load_bytes_relative(skb, 0, &version, 1, BPF_HDR_START_NET))
        return 0;
    if ((version >> 4) == 4) {
        remote.address[10] = 0xff;
        remote.address[11] = 0xff;
        if (bpf_skb_load_bytes_relative(skb, outgoing ? 16 : 12, &remote.address[12], 4, BPF_HDR_START_NET))
            return 0;
    } else if ((version >> 4) == 6) {
        if (bpf_skb_load_bytes_relative(skb, outgoing ? 24 : 8, remote.address, 16, BPF_HDR_START_NET))
            return 0;
    } else {
        return 0;
    }
    if (bpf_map_lookup_elem(&protected_ips, &remote))
        return 0;
    if (mode == 0)
        return 1;
    if (mode == 2)
        return bpf_map_lookup_elem(&allowlist, &remote) != 0;
    if (mode == 3) {
        __u32 *global = bpf_map_lookup_elem(&public_ips, &remote);
        return global && *global;
    }
    return 0;
}

// Shared token bucket per identity and direction. Rates are bytes/second.
// Credit is in billionths of a byte, with at most one second of burst.
// The host caps rates at 10^10, so the multiplication fits in 64 bits.
static __always_inline int account(struct __sk_buff *skb, int outgoing)
{
    __u64 id = bpf_skb_cgroup_id(skb);
    struct rule *policy = bpf_map_lookup_elem(&rules, &id);
    struct counters *stats = bpf_map_lookup_elem(&totals, &id);
    if (!id || !stats || !policy)
        return 0;
    int pass = permitted(skb, policy->mode, outgoing);
    __u64 rate = outgoing ? policy->egress : policy->ingress;
    __u64 now = bpf_ktime_get_ns();
    __u64 length = skb->len;
    struct flow *flow = outgoing ? &stats->out : &stats->in;
    bpf_spin_lock(&stats->lock);
    if (pass && rate) {
        __u64 dt = now > flow->last_ns ? now - flow->last_ns : 0;
        if (dt > 1000000000)
            dt = 1000000000;
        __u64 earned = rate * dt;
        __u64 cap = (rate > 65536 ? rate : 65536) * 1000000000ULL;
        if (!flow->last_ns || flow->credit >= cap - earned)
            flow->credit = cap;
        else
            flow->credit += earned;
        if (now > flow->last_ns)
            flow->last_ns = now;
        __u64 cost = length * 1000000000ULL;
        if (flow->credit < cost) {
            flow->throttled += length;
            pass = 0;
        } else {
            flow->credit -= cost;
        }
    }
    if (pass)
        flow->accepted += length;
    else
        flow->rejected += length;
    bpf_spin_unlock(&stats->lock);
    return pass;
}
SEC("cgroup_skb/ingress")
int workspace_in(struct __sk_buff *skb) { return account(skb, 0); }
SEC("cgroup_skb/egress")
int workspace_out(struct __sk_buff *skb) { return account(skb, 1); }
char LICENSE[] SEC("license") = "GPL";
