package com.lebond2021.kanjia.discover

import android.app.Activity
import android.app.AlertDialog
import android.content.Intent
import android.graphics.Color
import android.graphics.drawable.GradientDrawable
import android.os.Bundle
import android.text.InputType
import android.util.TypedValue
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.BaseAdapter
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ListView
import android.widget.TextView
import com.lebond2021.kanjia.R
import com.lebond2021.kanjia.board.BoardActivity
import com.lebond2021.kanjia.data.Prefs
import com.lebond2021.kanjia.data.Urls
import com.lebond2021.kanjia.login.LoginActivity

class DiscoverActivity : Activity() {

    private val items = mutableListOf<Server>()
    private val found = mutableSetOf<String>()
    private lateinit var adapter: ServerAdapter
    private lateinit var status: TextView
    private lateinit var list: ListView
    private var handle: ScanHandle? = null
    private var autoOpened = false
    private var scanned = 0
    private var total = 0

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        Prefs.init(this)
        // A saved session goes straight to the board. A dead token is caught
        // by the board's own 401 path, which clears it and asks for a login.
        if (Prefs.token.isNotEmpty() && Prefs.server.isNotEmpty()) {
            startActivity(Intent(this, BoardActivity::class.java))
            finish()
            return
        }
        setContentView(build())
        seedRecent()
        startScan()
    }

    override fun onDestroy() {
        handle?.cancel()
        super.onDestroy()
    }

    private fun build(): View {
        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(getColor(R.color.bg))
            setPadding(dp(28), dp(24), dp(28), dp(18))
        }

        root.addView(text(getString(R.string.app_name), 26f, R.color.text, true))
        root.addView(text("局域网里的看家服务", 14f, R.color.dim, false).apply {
            setPadding(0, dp(4), 0, dp(14))
        })

        status = text("准备扫描…", 14f, R.color.accent, false)
        root.addView(status)

        list = ListView(this).apply {
            divider = null
            dividerHeight = dp(8)
            setBackgroundColor(Color.TRANSPARENT)
            isFocusable = true
        }
        adapter = ServerAdapter()
        list.adapter = adapter
        list.setOnItemClickListener { _, _, position, _ ->
            val s = items[position]
            openLogin(s.url)
        }
        root.addView(
            list,
            LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f)
        )

        val row = LinearLayout(this).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.CENTER_VERTICAL
            setPadding(0, dp(12), 0, 0)
        }
        row.addView(button("手动输入") { askAddress() }, weight())
        row.addView(space(12))
        row.addView(button("重新扫描") { startScan() }, weight())
        root.addView(row)
        return root
    }

    private fun seedRecent() {
        for (u in Prefs.recent()) {
            if (found.add(u)) items.add(Server(u, "上次连接"))
        }
        adapter.notifyDataSetChanged()
        if (items.isNotEmpty()) list.requestFocus()
    }

    private fun startScan() {
        handle?.cancel()
        handle = null
        autoOpened = false
        scanned = 0
        val hosts = Scanner.localHosts()
        total = hosts.size
        status.text = if (total == 0) {
            "没有找到可用的局域网地址，请手动输入"
        } else {
            "正在扫描 $total 个地址…"
        }
        handle = Scanner.scan(
            hosts,
            onFound = { s ->
                runOnUiThread {
                    if (found.add(s.url)) {
                        items.add(s)
                        adapter.notifyDataSetChanged()
                    }
                }
            },
            onProgress = { done, all ->
                scanned = done
                if (done % 8 == 0 || done == all) {
                    runOnUiThread {
                        status.text = "正在扫描 $done/$all · 已找到 ${items.count { it.version != "上次连接" }} 个"
                    }
                }
            },
            onDone = {
                runOnUiThread { scanFinished() }
            }
        )
    }

    private fun scanFinished() {
        val hits = items.filter { it.version != "上次连接" }
        status.text = if (hits.isEmpty()) {
            "没找到看家服务（扫了 $total 个地址）"
        } else {
            "找到 ${hits.size} 个看家服务"
        }
        if (!autoOpened && hits.size == 1) {
            autoOpened = true
            openLogin(hits.first().url)
        }
    }

    private fun askAddress() {
        val input = EditText(this).apply {
            inputType = InputType.TYPE_CLASS_TEXT or InputType.TYPE_TEXT_VARIATION_URI
            setSingleLine(true)
            hint = "192.168.50.20:8600"
            setText(Prefs.recent().firstOrNull()?.removePrefix("http://") ?: "")
        }
        AlertDialog.Builder(this)
            .setTitle("手动输入地址")
            .setView(input)
            .setPositiveButton("连接") { _, _ ->
                val url = Urls.normalize(input.text.toString())
                if (url.isNotEmpty()) openLogin(url) else status.text = "地址不能为空"
            }
            .setNegativeButton("取消", null)
            .show()
    }

    private fun openLogin(url: String) {
        val clean = Urls.normalize(url)
        Prefs.rememberServer(clean)
        startActivity(Intent(this, LoginActivity::class.java).putExtra("server", clean))
    }

    private fun text(s: String, size: Float, color: Int, bold: Boolean): TextView =
        TextView(this).apply {
            text = s
            setTextSize(TypedValue.COMPLEX_UNIT_SP, size)
            setTextColor(getColor(color))
            if (bold) setTypeface(typeface, android.graphics.Typeface.BOLD)
        }

    private fun button(label: String, onClick: () -> Unit): Button =
        Button(this).apply {
            text = label
            isAllCaps = false
            setTextColor(getColor(R.color.text))
            background = GradientDrawable().apply {
                cornerRadius = dp(10).toFloat()
                setColor(getColor(R.color.tile))
                setStroke(dp(1), getColor(R.color.dim))
            }
            setOnClickListener { onClick() }
        }

    private fun weight() = LinearLayout.LayoutParams(0, dp(46), 1f)

    private fun space(w: Int) = View(this).apply {
        layoutParams = LinearLayout.LayoutParams(dp(w), 1)
    }

    private fun dp(v: Int) = (v * resources.displayMetrics.density).toInt()

    private inner class ServerAdapter : BaseAdapter() {
        override fun getCount() = items.size
        override fun getItem(position: Int) = items[position]
        override fun getItemId(position: Int) = position.toLong()

        override fun getView(position: Int, convertView: View?, parent: ViewGroup?): View {
            val box = (convertView as? LinearLayout) ?: LinearLayout(this@DiscoverActivity).apply {
                orientation = LinearLayout.VERTICAL
                setPadding(dp(16), dp(12), dp(16), dp(12))
                background = GradientDrawable().apply {
                    cornerRadius = dp(12).toFloat()
                    setColor(getColor(R.color.tile))
                }
                addView(TextView(this@DiscoverActivity).apply { id = 1 })
                addView(TextView(this@DiscoverActivity).apply { id = 2 })
            }
            val s = items[position]
            val title = box.findViewById<TextView>(1)
            val sub = box.findViewById<TextView>(2)
            title.text = s.host
            title.setTextColor(getColor(R.color.text))
            title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 17f)
            sub.text = if (s.version == "上次连接") "上次连接 · 点击登录" else "${s.version} · 点击登录"
            sub.setTextColor(getColor(R.color.dim))
            sub.setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            sub.setPadding(0, dp(2), 0, 0)
            return box
        }
    }
}
