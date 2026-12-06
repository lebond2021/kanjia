package com.lebond2021.kanjia.events

import android.app.Activity
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.util.LruCache
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.BaseAdapter
import android.widget.Button
import android.widget.ImageView
import android.widget.LinearLayout
import android.widget.ListView
import android.widget.TextView
import android.widget.Toast
import com.lebond2021.kanjia.R
import com.lebond2021.kanjia.board.BoardActivity
import com.lebond2021.kanjia.data.Api
import com.lebond2021.kanjia.data.ApiException
import com.lebond2021.kanjia.data.Net
import com.lebond2021.kanjia.data.Prefs
import com.lebond2021.kanjia.data.Urls
import com.lebond2021.kanjia.login.LoginActivity
import okhttp3.Request
import org.json.JSONArray
import org.json.JSONObject
import java.text.SimpleDateFormat
import java.util.Calendar
import java.util.Date
import java.util.Locale
import java.util.concurrent.Executors

private data class Ev(
    val id: Long,
    val type: String,
    val lensId: String,
    val startMS: Long,
    val score: Double,
    val who: String,
    val hasClip: Boolean,
)

/**
 * The list the phone was missing: what happened, with a thumbnail, and one tap
 * to the clip. It reads the same /api/events the browser does.
 */
class EventsActivity : Activity() {

    private val io = Executors.newSingleThreadExecutor()
    private val ui = Handler(Looper.getMainLooper())
    private val events = mutableListOf<Ev>()
    private val lensNames = mutableMapOf<String, String>()
    private val thumbs = LruCache<String, Bitmap>(64)

    private lateinit var server: String
    private lateinit var token: String
    private lateinit var list: ListView
    private lateinit var adapter: EventAdapter
    private lateinit var status: TextView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Prefs.init(this)
        server = Prefs.server
        token = Prefs.token
        if (server.isEmpty() || token.isEmpty()) {
            toLogin()
            return
        }
        setContentView(build())
        load()
    }

    override fun onResume() {
        super.onResume()
        if (::adapter.isInitialized && events.isNotEmpty()) load()
    }

    override fun onDestroy() {
        ui.removeCallbacksAndMessages(null)
        io.shutdownNow()
        super.onDestroy()
    }

    // ---- layout -----------------------------------------------------------

    private fun build(): View {
        val column = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(getColor(R.color.bg))
        }

        val bar = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(dp(16), dp(8), dp(16), dp(8))
        }
        bar.addView(TextView(this).apply {
            text = "事件"
            setTextColor(getColor(R.color.text))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 18f)
            setTypeface(typeface, Typeface.BOLD)
        }, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
        bar.addView(barButton("刷新") { load() })
        bar.addView(barButton("看板") {
            startActivity(Intent(this, BoardActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP))
            finish()
        })
        column.addView(bar)

        status = TextView(this).apply {
            text = "正在读取…"
            setTextColor(getColor(R.color.dim))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 12f)
            setPadding(dp(16), 0, dp(16), dp(6))
        }
        column.addView(status)

        list = ListView(this).apply {
            divider = GradientDrawable().apply { setColor(getColor(R.color.bg)) }
            dividerHeight = dp(6)
            setPadding(dp(10), 0, dp(10), dp(10))
            clipToPadding = false
            setSelector(android.R.color.transparent)
        }
        adapter = EventAdapter()
        list.adapter = adapter
        list.setOnItemClickListener { _, _, position, _ ->
            events.getOrNull(position)?.let { openEvent(it) }
        }
        column.addView(list, LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f))
        return column
    }

    private fun barButton(label: String, onClick: () -> Unit): Button =
        Button(this).apply {
            text = label
            isAllCaps = false
            setTextColor(getColor(R.color.text))
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            background = GradientDrawable().apply {
                cornerRadius = dp(8).toFloat()
                setColor(getColor(R.color.tile))
                setStroke(dp(1), getColor(R.color.dim))
            }
            minWidth = 0
            minimumWidth = 0
            setPadding(dp(14), dp(4), dp(14), dp(4))
            setOnClickListener { onClick() }
            layoutParams = LinearLayout.LayoutParams(
                ViewGroup.LayoutParams.WRAP_CONTENT, dp(36)
            ).apply { marginStart = dp(8) }
        }

    // ---- data -------------------------------------------------------------

    private fun load() {
        status.text = "正在读取…"
        io.execute {
            try {
                val api = Api(server, token)
                if (lensNames.isEmpty()) {
                    runCatching { fillLensNames(api.get("/api/cameras")) }
                }
                val res = api.get("/api/events?limit=80")
                val rows = parseEvents(res)
                ui.post {
                    events.clear()
                    events.addAll(rows)
                    adapter.notifyDataSetChanged()
                    status.text = if (rows.isEmpty()) "还没有事件" else "最近 ${rows.size} 条 · $server"
                }
            } catch (e: ApiException) {
                ui.post {
                    if (e.status == 401) {
                        Prefs.clearSession()
                        toLogin()
                    } else {
                        status.text = "读取失败：${e.message}"
                    }
                }
            } catch (t: Throwable) {
                ui.post { status.text = "连不上 $server（${t.message ?: "网络错误"}）" }
            }
        }
    }

    private fun fillLensNames(res: JSONObject) {
        val cams = res.optJSONArray("cameras") ?: return
        for (i in 0 until cams.length()) {
            val lenses = cams.optJSONObject(i)?.optJSONArray("lenses") ?: continue
            for (j in 0 until lenses.length()) {
                val l = lenses.optJSONObject(j) ?: continue
                val id = l.optString("id")
                if (id.isNotEmpty()) lensNames[id] = l.optString("name", id)
            }
        }
    }

    private fun parseEvents(res: JSONObject): List<Ev> {
        val arr: JSONArray = res.optJSONArray("events") ?: return emptyList()
        val out = ArrayList<Ev>(arr.length())
        for (i in 0 until arr.length()) {
            val e = arr.optJSONObject(i) ?: continue
            val id = e.optLong("id")
            if (id <= 0) continue
            out.add(
                Ev(
                    id = id,
                    type = e.optString("type"),
                    lensId = e.optString("lens_id"),
                    startMS = e.optLong("start_ms"),
                    score = e.optDouble("score", 0.0),
                    who = namesOf(e),
                    hasClip = e.optString("clip_path").isNotEmpty(),
                )
            )
        }
        return out
    }

    private fun namesOf(e: JSONObject): String {
        val faces = e.optJSONArray("faces") ?: return ""
        val out = LinkedHashSet<String>()
        for (i in 0 until faces.length()) {
            val n = faces.optJSONObject(i)?.optString("name").orEmpty()
            if (n.isNotEmpty()) out.add(n)
        }
        return out.joinToString("、")
    }

    // ---- thumbnails -------------------------------------------------------

    private fun thumbFor(ev: Ev, view: ImageView) {
        val key = ev.id.toString()
        thumbs.get(key)?.let {
            view.setImageBitmap(it)
            return
        }
        view.setImageBitmap(null)
        io.execute {
            val bmp = try {
                val req = Request.Builder()
                    .url(Urls.normalize(server) + "/api/events/${ev.id}/thumb?w=320")
                    .header("Authorization", "Bearer $token")
                    .build()
                Net.client.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) null
                    else BitmapFactory.decodeStream(resp.body?.byteStream())
                }
            } catch (t: Throwable) {
                null
            }
            if (bmp != null) {
                thumbs.put(key, bmp)
                ui.post { adapter.notifyDataSetChanged() }
            }
        }
    }

    // ---- rows -------------------------------------------------------------

    /**
     * Rows are focusable so a remote can walk them, and a focusable item stops
     * ListView from ever calling onItemClick — so the row itself is the click
     * target and the list listener stays as a fallback for touch.
     */
    private fun openEvent(ev: Ev) {
        if (!ev.hasClip) {
            Toast.makeText(this, "这段事件还没生成切片", Toast.LENGTH_SHORT).show()
            return
        }
        startActivity(
            Intent(this, ClipActivity::class.java)
                .putExtra("id", ev.id)
                .putExtra("title", "${typeLabel(ev.type)} · ${lensName(ev.lensId)}")
        )
    }

    private inner class EventAdapter : BaseAdapter() {
        override fun getCount() = events.size
        override fun getItem(position: Int) = events[position]
        override fun getItemId(position: Int) = events[position].id

        override fun getView(position: Int, convertView: View?, parent: ViewGroup?): View {
            val row = convertView as? LinearLayout ?: newRow()
            val ev = events[position]
            val thumb = row.getChildAt(0) as ImageView
            val text = row.getChildAt(1) as LinearLayout
            val head = text.getChildAt(0) as TextView
            val sub = text.getChildAt(1) as TextView

            val who = if (ev.who.isEmpty()) "" else " · ${ev.who}"
            head.text = "${typeLabel(ev.type)} · ${lensName(ev.lensId)}$who"
            val score = if (ev.score > 0) String.format(Locale.US, " · %.2f", ev.score) else ""
            sub.text = "${whenText(ev.startMS)}$score${if (ev.hasClip) "" else " · 无切片"}"
            thumbFor(ev, thumb)

            row.background = card(row.hasFocus())
            row.setOnFocusChangeListener { _, focused -> row.background = card(focused) }
            row.setOnClickListener { openEvent(ev) }
            return row
        }

        private fun newRow(): LinearLayout {
            val row = LinearLayout(this@EventsActivity).apply {
                orientation = LinearLayout.HORIZONTAL
                gravity = Gravity.CENTER_VERTICAL
                isFocusable = true
                isFocusableInTouchMode = true
                setPadding(dp(8), dp(8), dp(8), dp(8))
                background = card(false)
            }
            row.addView(ImageView(this@EventsActivity).apply {
                scaleType = ImageView.ScaleType.CENTER_CROP
                setBackgroundColor(getColor(R.color.bg))
            }, LinearLayout.LayoutParams(dp(112), dp(63)))

            val text = LinearLayout(this@EventsActivity).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(dp(12), 0, 0, 0)
            }
            text.addView(TextView(this@EventsActivity).apply {
                setTextColor(getColor(R.color.text))
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 14f)
                maxLines = 1
                ellipsize = android.text.TextUtils.TruncateAt.END
            })
            text.addView(TextView(this@EventsActivity).apply {
                setTextColor(getColor(R.color.dim))
                setTextSize(TypedValue.COMPLEX_UNIT_SP, 11f)
                maxLines = 1
            })
            row.addView(text, LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f))
            return row
        }

        private fun card(focused: Boolean) = GradientDrawable().apply {
            cornerRadius = dp(10).toFloat()
            setColor(getColor(R.color.tile))
            setStroke(dp(if (focused) 2 else 1), getColor(if (focused) R.color.accent else R.color.dim))
        }
    }

    // ---- helpers ----------------------------------------------------------

    private fun lensName(id: String): String = lensNames[id] ?: id.substringBefore('#')

    private fun typeLabel(t: String) = when (t) {
        "person" -> "人"
        "vehicle" -> "车"
        "pet" -> "宠物"
        "motion" -> "移动"
        "clip" -> "录像"
        else -> t.ifEmpty { "事件" }
    }

    private fun whenText(ms: Long): String {
        if (ms <= 0) return ""
        val now = Calendar.getInstance()
        val then = Calendar.getInstance().apply { timeInMillis = ms }
        val sameDay = now.get(Calendar.YEAR) == then.get(Calendar.YEAR) &&
            now.get(Calendar.DAY_OF_YEAR) == then.get(Calendar.DAY_OF_YEAR)
        val fmt = SimpleDateFormat(if (sameDay) "HH:mm:ss" else "MM-dd HH:mm", Locale.getDefault())
        return fmt.format(Date(ms))
    }

    private fun toLogin() {
        startActivity(Intent(this, LoginActivity::class.java))
        finish()
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()
}
