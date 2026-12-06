package com.lebond2021.kanjia.discover

import com.lebond2021.kanjia.data.Api
import java.net.Inet4Address
import java.net.InetAddress
import java.net.NetworkInterface
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicInteger

data class Server(val url: String, val version: String) {
    val host: String get() = url.removePrefix("http://").removePrefix("https://")
}

class ScanHandle internal constructor(private val pool: java.util.concurrent.ExecutorService) {
    @Volatile
    var cancelled: Boolean = false
        private set

    fun cancel() {
        cancelled = true
        pool.shutdownNow()
    }
}

/**
 * There is no mDNS or SSDP service to discover: the server only speaks HTTP.
 * So the app walks its own subnet and asks every address for /api/version.
 * A kanjia answers with a version and an OS field; a random web server on
 * port 8600 answers with something else and is dropped.
 */
object Scanner {
    const val PORT = 8600
    const val MAX_HOSTS = 1024
    private const val THREADS = 32

    fun localHosts(): List<String> {
        val out = LinkedHashSet<String>()
        val ifaces = NetworkInterface.getNetworkInterfaces() ?: return emptyList()
        for (nif in ifaces) {
            if (!nif.isUp || nif.isLoopback || nif.isVirtual) continue
            for (addr in nif.inetAddresses) {
                if (addr !is Inet4Address) continue
                if (addr.isLoopbackAddress || addr.isLinkLocalAddress) continue
                val octets = addr.address.map { it.toInt() and 0xFF }
                if (octets.size != 4) continue
                out += hostsFor(octets, prefixLength(nif, addr))
                if (out.size >= MAX_HOSTS) return out.take(MAX_HOSTS)
            }
        }
        return out.toList()
    }

    /**
     * Home routers hand out /24. A /16 would mean 65k probes, so anything wider
     * than /24 is narrowed to the /24 that contains this address.
     */
    fun hostsFor(octets: List<Int>, prefix: Int): List<String> {
        if (octets.size != 4) return emptyList()
        val bits = prefix.coerceIn(24, 30)
        val base = ((octets[0].toLong() shl 24) or (octets[1].toLong() shl 16) or
            (octets[2].toLong() shl 8) or octets[3].toLong()) and 0xFFFFFFFFL
        val mask = (0xFFFFFFFFL shl (32 - bits)) and 0xFFFFFFFFL
        val net = base and mask
        val size = 1L shl (32 - bits)
        val out = ArrayList<String>()
        var i = net + 1
        val last = net + size - 2
        while (i <= last && out.size < MAX_HOSTS) {
            out += "${(i shr 24) and 0xFF}.${(i shr 16) and 0xFF}.${(i shr 8) and 0xFF}.${i and 0xFF}"
            i++
        }
        return out
    }

    private fun prefixLength(nif: NetworkInterface, addr: InetAddress): Int {
        val found = nif.interfaceAddresses.firstOrNull { it.address == addr } ?: return 24
        return found.networkPrefixLength.toInt()
    }

    fun scan(
        hosts: List<String>,
        onFound: (Server) -> Unit,
        onProgress: (done: Int, total: Int) -> Unit,
        onDone: () -> Unit
    ): ScanHandle {
        val pool = Executors.newFixedThreadPool(THREADS)
        val handle = ScanHandle(pool)
        val done = AtomicInteger()
        val total = hosts.size
        if (total == 0) {
            onDone()
            pool.shutdown()
            return handle
        }
        for (h in hosts) {
            pool.execute {
                if (handle.cancelled) return@execute
                val url = "http://$h:$PORT"
                val version = Api.probe(url)
                if (version != null) {
                    onFound(Server(url, version.optString("version")))
                }
                val n = done.incrementAndGet()
                onProgress(n, total)
                if (n == total) onDone()
            }
        }
        pool.shutdown()
        return handle
    }
}
