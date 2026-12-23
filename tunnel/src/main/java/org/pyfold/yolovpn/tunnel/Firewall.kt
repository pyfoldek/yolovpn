package org.pyfold.yolovpn.tunnel

import kotlinx.serialization.Serializable

/** What an app may not use, as bits: the network that a packet leaves through. */
@Serializable
data class Wall(
    val on: Boolean = false,
    /** package -> bits of what is closed for it */
    val closed: Map<String, Int> = emptyMap(),
    /** apps that are in no list get nothing, also those that are installed later */
    val strict: Boolean = false,
    /** past the VPN go only the apps of the direct rooms, even when the VPN has fallen */
    val onlyVpn: Boolean = false,
    /** packages that strict lets through */
    val known: List<String> = emptyList(),
) {
    companion object {
        const val WIFI = 1
        const val MOBILE = 2
        const val VPN = 4
        const val LAN = 8
        const val ALL = WIFI or MOBILE or VPN or LAN
    }
}

/**
 * The firewall in the kernel. It works without the VPN and before the first unlock: the same script lies where Magisk,
 * KernelSU and APatch run it at boot.
 */
object Firewall {
    private const val CHAIN = "yolofw"
    private const val NEW = "yolofwnew"
    private const val BOOT = "/data/adb/service.d/yolovpn-firewall.sh"
    private const val APPS = "10000-2000000000"
    private val wifi = listOf("wlan+", "swlan+", "eth+")
    private val mobile = listOf("rmnet+", "r_rmnet+", "rev_rmnet+", "ccmni+", "v4-rmnet+", "v4-ccmni+", "pdp+", "wwan+", "ppp+", "seth+", "clat+")
    private val vpn = listOf("tun+")
    private val near4 = listOf("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "224.0.0.0/4", "255.255.255.255/32")
    private val near6 = listOf("fc00::/7", "fe80::/10", "ff00::/8")

    private fun rules(w: Wall, own: Int, direct: Set<Int>, uid: (String) -> Int?, six: Boolean): String = buildString {
        val reject = "-j REJECT --reject-with " + if (six) "icmp6-port-unreachable" else "icmp-port-unreachable"
        val near = if (six) near6 else near4
        appendLine("*filter")
        appendLine(":$CHAIN - [0:0]")
        appendLine(":$NEW - [0:0]")
        appendLine("-A $CHAIN -o lo -j RETURN")
        // the tunnel itself has to get out
        appendLine("-A $CHAIN -m owner --uid-owner $own -j RETURN")
        // apps may share one uid; what is closed for one of them is closed for all, the kernel can't tell them apart
        val bits = HashMap<Int, Int>()
        for ((p, b) in w.closed) uid(p)?.let { bits[it] = (bits[it] ?: 0) or b }
        for ((id, b) in bits.toSortedMap()) {
            if (b == 0 || id == own) continue
            val who = "-m owner --uid-owner $id"
            val mark = "-m comment --comment u$id"
            if (b and Wall.ALL == Wall.ALL) {
                appendLine("-A $CHAIN $who $mark $reject")
                continue
            }
            // inside the tunnel there is no home network
            if (b and Wall.LAN != 0) for (n in near) for (o in wifi) appendLine("-A $CHAIN -o $o -d $n $who $mark $reject")
            // who has the home network but no Wi-Fi keeps the first
            else if (b and Wall.WIFI != 0) for (n in near) for (o in wifi) appendLine("-A $CHAIN -o $o -d $n $who -j RETURN")
            val out = (if (b and Wall.WIFI != 0) wifi else emptyList()) + (if (b and Wall.MOBILE != 0) mobile else emptyList()) + if (b and Wall.VPN != 0) vpn else emptyList()
            for (o in out) appendLine("-A $CHAIN -o $o $who $mark $reject")
        }
        if (w.strict) {
            // a chain of its own: who is known goes on to the rules below, and nobody else gets to them
            for (id in (w.known.mapNotNull(uid) + bits.keys + direct).toSortedSet()) appendLine("-A $NEW -m owner --uid-owner $id -j RETURN")
            appendLine("-A $NEW -m owner --uid-owner $APPS -m comment --comment new $reject")
            appendLine("-A $CHAIN -j $NEW")
        }
        if (w.onlyVpn) {
            for (id in direct) appendLine("-A $CHAIN -m owner --uid-owner $id -j RETURN")
            for (n in near) for (o in wifi) appendLine("-A $CHAIN -o $o -d $n -m owner --uid-owner $APPS -j RETURN")
            for (o in wifi + mobile) appendLine("-A $CHAIN -o $o -m owner --uid-owner $APPS -m comment --comment past $reject")
        }
        appendLine("COMMIT")
    }

    private fun script(w: Wall, own: Int, direct: Set<Int>, uid: (String) -> Int?): String = buildString {
        appendLine("#!/system/bin/sh")
        appendLine("# made by YoloVPN, the app writes it anew with every change")
        appendLine("fail=0")
        for ((tool, six) in listOf("iptables" to false, "ip6tables" to true)) {
            appendLine("$tool-restore -w 10 --noflush <<'RULES' || fail=1")
            append(rules(w, own, direct, uid, six))
            appendLine("RULES")
            appendLine("if [ \$fail = 0 ]; then $tool -w 10 -C OUTPUT -j $CHAIN 2>/dev/null || $tool -w 10 -I OUTPUT 1 -j $CHAIN || fail=1; fi")
        }
    }

    fun apply(w: Wall, own: Int, direct: Set<Int>, uid: (String) -> Int?): Root.Result {
        if (!w.on) return off()
        val s = script(w, own, direct, uid)
        val boot = "if [ -d /data/adb/service.d ]; then cat > $BOOT.new <<'BOOTSCRIPT'\n$s\nBOOTSCRIPT\nchmod 700 $BOOT.new && mv $BOOT.new $BOOT; else echo noboot; fi\n"
        val r = Root.run("$s\n$boot\n[ \$fail = 0 ]")
        // half of the rules is worse than none: it looks closed and is not
        if (!r.ok) off()
        return r
    }

    fun off(): Root.Result = Root.run(
        buildString {
            for (t in listOf("iptables", "ip6tables")) {
                appendLine("while $t -w 10 -D OUTPUT -j $CHAIN 2>/dev/null; do :; done")
                appendLine("$t -w 10 -F $CHAIN 2>/dev/null; $t -w 10 -X $CHAIN 2>/dev/null")
                appendLine("$t -w 10 -F $NEW 2>/dev/null; $t -w 10 -X $NEW 2>/dev/null")
            }
            appendLine("rm -f $BOOT $BOOT.new")
            appendLine("true")
        },
    )

    /** How many packets were stopped: by uid, "past" for those past the VPN and "new" for unknown apps. */
    fun stopped(): Map<String, Long> {
        val r = Root.run("for t in iptables ip6tables; do for c in $CHAIN $NEW; do \$t -w 5 -nvxL \$c 2>/dev/null; done; done", 10)
        val out = HashMap<String, Long>()
        val mark = Regex("""/\* (u\d+|past|new) \*/""")
        for (l in r.out.lines()) {
            val m = mark.find(l) ?: continue
            val n = l.trim().substringBefore(' ').toLongOrNull() ?: continue
            out.merge(m.groupValues[1].removePrefix("u"), n, Long::plus)
        }
        return out
    }
}

/** Sends the devices of the access point through the tunnel. Android itself always sends them past it. */
object Share {
    private const val NAT = "yoloshare"
    private const val PREF = 17600

    private val names = Regex("[A-Za-z0-9_.-]{1,15}")

    fun on(devices: Collection<String>, dns: String): Root.Result = Root.run(
        buildString {
            append(clean())
            appendLine("tun=$(ip -o -4 addr show | grep ' 172\\.19\\.0\\.1/' | awk '{print \$2}' | head -n1)")
            appendLine("[ -n \"\$tun\" ] || { echo 'VPN ещё не поднялся'; exit 1; }")
            appendLine("set -e")
            for (t in listOf("iptables", "ip6tables")) {
                appendLine("$t -w 10 -N $NAT")
            }
            for (d in devices.filter(names::matches)) {
                appendLine("ip rule add iif $d lookup \$tun pref $PREF")
                appendLine("iptables -w 10 -A $NAT -i $d -o \$tun -j ACCEPT")
                appendLine("iptables -w 10 -A $NAT -i \$tun -o $d -j ACCEPT")
                // what does not fit into the tunnel does not go past it
                appendLine("iptables -w 10 -A $NAT -i $d -j REJECT")
                appendLine("ip6tables -w 10 -A $NAT -i $d -j REJECT")
            }
            // the answers find the devices in the table of the local networks
            appendLine("ip rule add iif \$tun lookup 97 pref ${PREF - 1}")
            appendLine("iptables -w 10 -I FORWARD 1 -j $NAT")
            appendLine("ip6tables -w 10 -I FORWARD 1 -j $NAT")
            appendLine("iptables -w 10 -t nat -N $NAT")
            appendLine("iptables -w 10 -t nat -A $NAT -o \$tun -j MASQUERADE")
            appendLine("iptables -w 10 -t nat -I POSTROUTING 1 -j $NAT")
            appendLine("iptables -w 10 -t nat -N ${NAT}dns")
            for (d in devices.filter(names::matches)) for (p in listOf("udp", "tcp")) {
                appendLine("iptables -w 10 -t nat -A ${NAT}dns -i $d -p $p --dport 53 -j DNAT --to-destination $dns:53")
            }
            appendLine("iptables -w 10 -t nat -I PREROUTING 1 -j ${NAT}dns")
        },
    )

    fun off(): Root.Result = Root.run(clean() + "true\n")

    private fun clean() = buildString {
        for (p in listOf(PREF, PREF - 1)) appendLine("while ip rule del pref $p 2>/dev/null; do :; done")
        for (t in listOf("iptables", "ip6tables")) {
            appendLine("while $t -w 10 -D FORWARD -j $NAT 2>/dev/null; do :; done")
            appendLine("$t -w 10 -F $NAT 2>/dev/null; $t -w 10 -X $NAT 2>/dev/null")
        }
        for ((from, chain) in listOf("POSTROUTING" to NAT, "PREROUTING" to "${NAT}dns")) {
            appendLine("while iptables -w 10 -t nat -D $from -j $chain 2>/dev/null; do :; done")
            appendLine("iptables -w 10 -t nat -F $chain 2>/dev/null; iptables -w 10 -t nat -X $chain 2>/dev/null")
        }
    }
}
