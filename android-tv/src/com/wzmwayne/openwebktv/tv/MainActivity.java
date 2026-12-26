package com.wzmwayne.openwebktv.tv;

import android.app.Activity;
import android.content.Intent;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.ColorDrawable;
import android.os.Bundle;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.WindowManager;
import android.widget.ArrayAdapter;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.ListView;
import android.widget.TextView;

import java.util.ArrayList;
import java.util.List;

public class MainActivity extends Activity {
    private final ArrayList<ServerScanner.Server> servers = new ArrayList<ServerScanner.Server>();
    private ArrayAdapter<ServerScanner.Server> adapter;
    private ListView listView;
    private TextView statusView;
    private Button rescanButton;
    private ServerScanner scanner;
    private boolean scanning;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON | WindowManager.LayoutParams.FLAG_FULLSCREEN);
        hideSystemUi();
        scanner = new ServerScanner();
        setContentView(buildUi());
        startScan();
    }

    private View buildUi() {
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        root.setBackgroundColor(Color.rgb(14, 14, 14));
        root.setPadding(dp(48), dp(28), dp(48), dp(22));

        TextView title = new TextView(this);
        title.setText("OPENwebKTV");
        title.setTextColor(Color.WHITE);
        title.setTextSize(TypedValue.COMPLEX_UNIT_SP, 34);
        title.setTypeface(null, Typeface.BOLD);
        root.addView(title);

        TextView subtitle = new TextView(this);
        subtitle.setText("Android TV · 局域网服务端");
        subtitle.setTextColor(Color.rgb(180, 180, 180));
        subtitle.setTextSize(TypedValue.COMPLEX_UNIT_SP, 17);
        subtitle.setPadding(0, 0, 0, dp(8));
        root.addView(subtitle);

        LinearLayout row = new LinearLayout(this);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.CENTER_VERTICAL);
        row.setPadding(0, dp(8), 0, dp(10));

        statusView = new TextView(this);
        statusView.setText("正在扫描局域网服务端…");
        statusView.setTextColor(Color.rgb(200, 200, 200));
        statusView.setTextSize(TypedValue.COMPLEX_UNIT_SP, 18);
        row.addView(statusView, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1f));

        rescanButton = new Button(this);
        rescanButton.setText("重新扫描");
        rescanButton.setTextSize(TypedValue.COMPLEX_UNIT_SP, 17);
        rescanButton.setFocusable(true);
        rescanButton.setOnClickListener(new View.OnClickListener() {
            @Override
            public void onClick(View v) {
                startScan();
            }
        });
        row.addView(rescanButton);
        root.addView(row);

        listView = new ListView(this);
        listView.setBackgroundColor(Color.TRANSPARENT);
        listView.setDivider(new ColorDrawable(Color.rgb(42, 42, 42)));
        listView.setDividerHeight(dp(1));
        listView.setChoiceMode(ListView.CHOICE_MODE_SINGLE);
        listView.setCacheColorHint(0);
        listView.setFocusable(true);
        listView.setFocusableInTouchMode(true);
        listView.setSelection(0);
        adapter = new ArrayAdapter<ServerScanner.Server>(this, android.R.layout.simple_list_item_activated_1, servers) {
            @Override
            public View getView(int position, View convertView, ViewGroup parent) {
                View view = super.getView(position, convertView, parent);
                TextView tv = (TextView) view;
                tv.setTextColor(Color.WHITE);
                tv.setTextSize(TypedValue.COMPLEX_UNIT_SP, 22);
                tv.setPadding(dp(16), dp(14), dp(16), dp(14));
                return view;
            }
        };
        listView.setAdapter(adapter);
        listView.setOnItemClickListener(new android.widget.AdapterView.OnItemClickListener() {
            @Override
            public void onItemClick(android.widget.AdapterView<?> parent, View view, int position, long id) {
                if (position >= 0 && position < servers.size()) openServer(servers.get(position));
            }
        });
        listView.setOnKeyListener(new View.OnKeyListener() {
            @Override
            public boolean onKey(View v, int keyCode, KeyEvent event) {
                if (keyCode == KeyEvent.KEYCODE_DPAD_CENTER || keyCode == KeyEvent.KEYCODE_ENTER || keyCode == KeyEvent.KEYCODE_BUTTON_A) {
                    if (event.getAction() == KeyEvent.ACTION_UP) openSelected();
                    return true;
                }
                return false;
            }
        });
        root.addView(listView, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f));

        TextView hint = new TextView(this);
        hint.setText("按 OK 连接所选服务端 · 选择“重新扫描”可重新搜索");
        hint.setTextColor(Color.rgb(140, 140, 140));
        hint.setTextSize(TypedValue.COMPLEX_UNIT_SP, 15);
        hint.setPadding(0, dp(10), 0, 0);
        root.addView(hint);
        return root;
    }

    private int dp(int value) {
        return (int) TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, value, getResources().getDisplayMetrics());
    }

    private void hideSystemUi() {
        getWindow().getDecorView().setSystemUiVisibility(
                View.SYSTEM_UI_FLAG_FULLSCREEN
                        | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                        | View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY);
    }

    @Override
    public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (hasFocus) hideSystemUi();
    }

    private void startScan() {
        scanning = true;
        servers.clear();
        if (adapter != null) adapter.notifyDataSetChanged();
        statusView.setText("正在扫描局域网服务端…");
        listView.requestFocus();
        scanner.scan(new ServerScanner.Listener() {
            @Override
            public void onProgress(List<ServerScanner.Server> found, int scanned, int total) {
                if (isFinishing() || isDestroyed()) return;
                updateServers(found);
                statusView.setText("正在扫描 " + scanned + "/" + total + " · 已发现 " + found.size() + " 个");
            }

            @Override
            public void onComplete(List<ServerScanner.Server> found) {
                if (isFinishing() || isDestroyed()) return;
                scanning = false;
                updateServers(found);
                if (found.isEmpty()) {
                    statusView.setText("未发现服务端（默认端口 6780）；请确认服务端已启动并与电视在同一局域网");
                    rescanButton.requestFocus();
                } else {
                    statusView.setText("发现 " + found.size() + " 个服务端 · 按 OK 连接");
                    listView.requestFocus();
                    if (listView.getSelectedItemPosition() < 0) listView.setSelection(0);
                }
            }
        });
    }

    private void updateServers(List<ServerScanner.Server> found) {
        servers.clear();
        servers.addAll(found);
        adapter.notifyDataSetChanged();
        if (!found.isEmpty()) {
            if (listView.getSelectedItemPosition() < 0) listView.setSelection(0);
            listView.requestFocus();
        }
    }

    private void openSelected() {
        if (servers.isEmpty()) return;
        int pos = listView.getSelectedItemPosition();
        if (pos < 0 || pos >= servers.size()) pos = 0;
        openServer(servers.get(pos));
    }

    private void openServer(ServerScanner.Server server) {
        Intent intent = new Intent(this, MvActivity.class);
        intent.putExtra(MvActivity.EXTRA_URL, server.mvUrl());
        startActivity(intent);
    }

    @Override
    public boolean onKeyDown(int keyCode, KeyEvent event) {
        if (keyCode == KeyEvent.KEYCODE_MENU || keyCode == KeyEvent.KEYCODE_REFRESH) {
            startScan();
            return true;
        }
        return super.onKeyDown(keyCode, event);
    }

    @Override
    protected void onResume() {
        super.onResume();
        if (scanner != null && servers.isEmpty() && !scanning) {
            startScan();
        }
    }

    @Override
    protected void onDestroy() {
        if (scanner != null) scanner.cancel();
        super.onDestroy();
    }
}
