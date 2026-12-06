package com.lebond2021.kanjia.net

import com.lebond2021.kanjia.data.Net
import com.lebond2021.kanjia.data.Urls
import okhttp3.Call
import okhttp3.Request
import org.json.JSONObject

/**
 * A small SSE reader for GET /api/events/stream.
 *
 * The server sends `retry: 3000`, then `event: event` / `data: {...}` blocks and
 * a `: ping` comment every 25 seconds. This class does the reading and the
 * reconnecting; the caller only sees notes.
 *
 * It is deliberately a thread, not a coroutine: the app has no coroutine
 * dependency and the loop is a straight line.
 */
class EventStream(
    private val server: String,
    private val token: String,
    private val onNote: (kind: String, data: JSONObject) -> Unit,
    private val onState: (connected: Boolean) -> Unit = {},
) {
    @Volatile private var stopped = false
    @Volatile private var call: Call? = null
    private var thread: Thread? = null

    fun start() {
        if (thread != null) return
        stopped = false
        thread = Thread({ loop() }, "event-stream").apply {
            isDaemon = true
            start()
        }
    }

    fun stop() {
        stopped = true
        call?.cancel()
        thread?.interrupt()
        thread = null
    }

    private fun loop() {
        var backoff = 1_000L
        while (!stopped) {
            try {
                val req = Request.Builder()
                    .url(Urls.normalize(server) + "/api/events/stream")
                    .header("Accept", "text/event-stream")
                    .header("Authorization", "Bearer $token")
                    .build()
                val c = Net.stream.newCall(req)
                call = c
                c.execute().use { resp ->
                    if (!resp.isSuccessful) throw IllegalStateException("HTTP ${resp.code}")
                    backoff = 1_000L
                    onState(true)
                    val src = resp.body!!.source()
                    var kind = "message"
                    val data = StringBuilder()
                    while (!stopped) {
                        val line = src.readUtf8Line() ?: break
                        when {
                            line.isEmpty() -> {
                                if (data.isNotEmpty()) {
                                    val payload = runCatching { JSONObject(data.toString()) }.getOrNull()
                                    if (payload != null) onNote(kind, payload)
                                }
                                kind = "message"
                                data.setLength(0)
                            }
                            line.startsWith("event:") -> kind = line.removePrefix("event:").trim()
                            line.startsWith("data:") -> data.append(line.removePrefix("data:").trim())
                            // ": ping" and anything else is a keep-alive or noise.
                        }
                    }
                }
            } catch (t: Throwable) {
                if (stopped) return
            } finally {
                onState(false)
            }
            if (stopped) return
            // A dropped stream is normal: the phone slept, the server restarted,
            // the Wi-Fi moved. Wait a little longer after each failure.
            try {
                Thread.sleep(backoff)
            } catch (e: InterruptedException) {
                return
            }
            backoff = (backoff * 2).coerceAtMost(30_000L)
        }
    }
}
