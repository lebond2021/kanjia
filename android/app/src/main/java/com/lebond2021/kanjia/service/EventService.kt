package com.lebond2021.kanjia.service

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.IBinder
import com.lebond2021.kanjia.R
import com.lebond2021.kanjia.data.Api
import com.lebond2021.kanjia.data.Prefs
import com.lebond2021.kanjia.events.EventsActivity
import com.lebond2021.kanjia.net.EventStream
import org.json.JSONObject
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import kotlin.concurrent.thread

/**
 * Keeps one SSE connection open while the app is in the background and turns
 * each new event into a notification.
 *
 * It is a foreground service because Android otherwise kills the socket within
 * a minute of the screen going off — and a notification that only arrives while
 * the app is open is not a notification.
 */
class EventService : Service() {

    companion object {
        const val CHANNEL_IDLE = "kanjia_idle"
        const val CHANNEL_EVENTS = "kanjia_events"
        private const val IDLE_ID = 1001
        private const val EVENT_ID = 1002
        private const val MIN_GAP_MS = 4_000L

        fun start(ctx: Context) {
            val i = Intent(ctx, EventService::class.java)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) ctx.startForegroundService(i)
            else ctx.startService(i)
        }

        fun stop(ctx: Context) {
            ctx.stopService(Intent(ctx, EventService::class.java))
        }
    }

    private var stream: EventStream? = null
    private var lastNotifyAt = 0L
    private val lensNames = HashMap<String, String>()
    private val clock = SimpleDateFormat("HH:mm:ss", Locale.getDefault())

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        Prefs.init(this)
        ensureChannels()
        startForeground(IDLE_ID, idleNotification())
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (Prefs.server.isEmpty() || Prefs.token.isEmpty()) {
            stopSelf()
            return START_NOT_STICKY
        }
        if (stream == null) {
            stream = EventStream(
                server = Prefs.server,
                token = Prefs.token,
                onNote = { kind, data -> if (kind == "event") onEvent(data) },
            ).also { it.start() }
        }
        if (lensNames.isEmpty()) loadLensNames()
        return START_STICKY
    }

    /**
     * An event carries only `lens_id`, and the id's first half is the camera,
     * not the lens — a notification saying "14e50f073c83a0d2" is useless. The
     * mapping is fetched once and kept for the life of the service.
     */
    private fun loadLensNames() {
        val server = Prefs.server
        val token = Prefs.token
        thread(name = "lens-names") {
            try {
                val res = Api(server, token).get("/api/cameras")
                val cams = res.optJSONArray("cameras") ?: return@thread
                val found = HashMap<String, String>()
                for (i in 0 until cams.length()) {
                    val lenses = cams.optJSONObject(i)?.optJSONArray("lenses") ?: continue
                    for (j in 0 until lenses.length()) {
                        val l = lenses.optJSONObject(j) ?: continue
                        val id = l.optString("id")
                        val name = l.optString("name")
                        if (id.isNotEmpty() && name.isNotEmpty()) found[id] = name
                    }
                }
                synchronized(lensNames) { lensNames.putAll(found) }
            } catch (_: Exception) {
                // offline, or the token went stale; the next start retries
            }
        }
    }

    private fun lensLabel(lensId: String): String =
        synchronized(lensNames) { lensNames[lensId] } ?: lensId.substringBefore('#')

    override fun onDestroy() {
        stream?.stop()
        stream = null
        super.onDestroy()
    }

    // ---- notifications ----------------------------------------------------

    private fun ensureChannels() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val nm = getSystemService(NotificationManager::class.java)
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL_IDLE, "后台监听", NotificationManager.IMPORTANCE_MIN).apply {
                description = "保持与服务器的连接，静默常驻"
                setShowBadge(false)
            }
        )
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL_EVENTS, "事件提醒", NotificationManager.IMPORTANCE_HIGH).apply {
                description = "有人经过、检测到移动时提醒"
                enableVibration(true)
            }
        )
    }

    private fun idleNotification(): Notification {
        val b = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O)
            Notification.Builder(this, CHANNEL_IDLE)
        else @Suppress("DEPRECATION") Notification.Builder(this)
        return b.setSmallIcon(R.drawable.ic_launcher)
            .setContentTitle("看家")
            .setContentText("正在监听事件")
            .setOngoing(true)
            .setContentIntent(openEvents())
            .build()
    }

    private fun onEvent(data: JSONObject) {
        val ev = data.optJSONObject("event") ?: return
        val now = System.currentTimeMillis()
        if (now - lastNotifyAt < MIN_GAP_MS) return
        lastNotifyAt = now

        val type = ev.optString("type")
        val lens = lensLabel(ev.optString("lens_id"))
        val who = names(ev)
        val title = when {
            who.isNotEmpty() -> "$who 出现在 $lens"
            type == "person" -> "有人出现在 $lens"
            type == "vehicle" -> "有车经过 $lens"
            type == "pet" -> "有宠物出现在 $lens"
            else -> "检测到移动 · $lens"
        }
        val when_ = clock.format(Date(ev.optLong("start_ms", now)))

        val b = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O)
            Notification.Builder(this, CHANNEL_EVENTS)
        else @Suppress("DEPRECATION") Notification.Builder(this)
        val n = b.setSmallIcon(R.drawable.ic_launcher)
            .setContentTitle(title)
            .setContentText(when_)
            .setAutoCancel(true)
            .setContentIntent(openEvents())
            .build()
        getSystemService(NotificationManager::class.java).notify(EVENT_ID, n)
    }

    private fun names(ev: JSONObject): String {
        val faces = ev.optJSONArray("faces") ?: return ""
        val out = LinkedHashSet<String>()
        for (i in 0 until faces.length()) {
            val name = faces.optJSONObject(i)?.optString("name").orEmpty()
            if (name.isNotEmpty()) out.add(name)
        }
        return out.joinToString("、")
    }

    private fun openEvents(): PendingIntent {
        val i = Intent(this, EventsActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        val flags = PendingIntent.FLAG_UPDATE_CURRENT or
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) PendingIntent.FLAG_IMMUTABLE else 0
        return PendingIntent.getActivity(this, 0, i, flags)
    }
}
