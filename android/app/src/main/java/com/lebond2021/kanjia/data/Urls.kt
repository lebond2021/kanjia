package com.lebond2021.kanjia.data

import java.net.URLEncoder

/**
 * URL helpers shared by the app and the JVM tests. Lens ids look like
 * `14e50f073c83a0d2#2`, and `#` starts a fragment unless it is encoded.
 */
object Urls {

    fun normalize(input: String): String {
        var s = input.trim()
        if (s.isEmpty()) return ""
        if (!s.startsWith("http://") && !s.startsWith("https://")) s = "http://$s"
        while (s.endsWith("/")) s = s.dropLast(1)
        return s
    }

    fun encodeSegment(s: String): String =
        URLEncoder.encode(s, "UTF-8").replace("+", "%20")

    /** height 0 means "copy the source through". */
    fun hls(server: String, lens: String, height: Int): String {
        val query = if (height <= 0) "" else "?codec=h264&height=$height"
        return "${normalize(server)}/hls/${encodeSegment(lens)}/index.m3u8$query"
    }
}
