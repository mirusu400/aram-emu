package io.github.mirusu400.aram.app;

import android.app.Activity;
import android.app.AlertDialog;
import android.annotation.TargetApi;
import android.content.ContentResolver;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.graphics.Rect;
import android.graphics.drawable.Icon;
import android.database.Cursor;
import android.media.AudioAttributes;
import android.media.AudioDeviceCallback;
import android.media.AudioDeviceInfo;
import android.media.AudioFocusRequest;
import android.media.AudioManager;
import android.net.Uri;
import android.os.Build;
import android.os.LocaleList;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;
import android.text.InputType;
import android.text.Editable;
import android.text.TextWatcher;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputMethodManager;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.Toast;

import android.app.ActivityOptions;
import android.content.Context;
import android.hardware.display.DisplayManager;
import android.hardware.input.InputManager;
import android.util.Log;
import android.view.Display;
import android.view.InputDevice;

import java.util.Locale;

import java.io.BufferedInputStream;
import java.io.BufferedOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.UUID;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.Map;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import go.Seq;
import io.github.mirusu400.aram.mobile.EbitenView;
import io.github.mirusu400.aram.mobile.Host;
import io.github.mirusu400.aram.mobile.Mobile;
import io.github.mirusu400.aram.mobile.PerformanceHost;
import io.github.mirusu400.aram.mobile.SearchInputHost;

public final class MainActivity extends Activity
        implements Host, PerformanceHost, SearchInputHost, AudioManager.OnAudioFocusChangeListener {
    private static final int REQUEST_DOCUMENT = 1001;
    private static final int REQUEST_EXPORT_DOCUMENT = 1002;
    private static final String STATE_PENDING_DOCUMENT_KIND = "pending_document_kind";
    private static final String STATE_PENDING_EXPORT_PATH = "pending_export_path";
    private static final String STATE_PENDING_EXPORT_TITLE = "pending_export_title";
    private static final String STATE_INTENT_PROCESS = "intent_process";
    private static final String STATE_INTENT_REQUEST = "intent_request";
    private static final String STATE_PENDING_IMPORTS = "pending_imports";
    private static final String PROCESS_ID = UUID.randomUUID().toString();
    private static final String ACTION_OPEN_GAME_SHORTCUT =
            "io.github.mirusu400.aram.action.OPEN_GAME_SHORTCUT";
    private static final String EXTRA_GAME_SHORTCUT_ID = "game_shortcut_id";
    private static final String GAME_SHORTCUT_PREFERENCES = "game_shortcuts";
    // Document kinds the shared frontend asks for. They match
    // frontend.DocumentKind* on the Go side.
    private static final String DOCUMENT_KIND_INPUT = "input";
    private static final String DOCUMENT_KIND_FIRMWARE = "firmware";
    private static final String DOCUMENT_KIND_SAVE_BACKUP = "save-backup";

    // Imports belong to the process, not to an Activity that can be recreated.
    // Pending requests stay registered until their main-thread delivery finishes.
    private static final ExecutorService importExecutor = Executors.newSingleThreadExecutor();
    private static final Handler mainHandler = new Handler(Looper.getMainLooper());
    private static final Map<String, Bundle> pendingImports = new LinkedHashMap<>();

    private IncomingIntentState incomingIntentState;

    private EbitenView gameView;
    private AlertDialog textInputDialog;
    private EditText searchEditor;
    private long searchRequest;
    private AudioManager audioManager;
    private AudioFocusRequest audioFocusRequest;
    private PerformanceTuner performanceTuner;
    private AudioDeviceCallback audioDeviceCallback;
    private String pendingDocumentKind = DOCUMENT_KIND_INPUT;
    private String pendingExportPath = "";
    private String pendingExportTitle = "";
    private InputManager inputManager;
    private InputManager.InputDeviceListener controllerListener;
    private AdMobController adMobController;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        Seq.setContext(getApplicationContext());
        incomingIntentState = new IncomingIntentState(
                PROCESS_ID,
                savedInstanceState == null ? null : savedInstanceState.getString(STATE_INTENT_PROCESS),
                savedInstanceState == null ? null : savedInstanceState.getString(STATE_INTENT_REQUEST)
        );
        getWindow().addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON);

        if (savedInstanceState != null) {
            String kind = savedInstanceState.getString(STATE_PENDING_DOCUMENT_KIND);
            if (kind != null && !kind.isEmpty()) {
                pendingDocumentKind = kind;
            }
            pendingExportPath = savedInstanceState.getString(
                    STATE_PENDING_EXPORT_PATH,
                    ""
            );
            pendingExportTitle = savedInstanceState.getString(
                    STATE_PENDING_EXPORT_TITLE,
                    ""
            );
        }

        // The Go runtime sees none of Android's locale configuration, so the
        // device language is handed over before the frontend reads its
        // settings and picks a first-run default.
        Mobile.configureLocale(deviceLanguageTag());
        audioManager = (AudioManager) getSystemService(AUDIO_SERVICE);
        configureAudioOutput();
        observeAudioOutput();
        Mobile.configureStorage(getFilesDir().getAbsolutePath());
        Mobile.setHost(this);
        Mobile.setSearchInputHost(this);
        performanceTuner = new PerformanceTuner(getApplicationContext());
        Mobile.setPerformanceHost(this);

        gameView = new EbitenView(this);
        gameView.setFocusable(true);
        gameView.setFocusableInTouchMode(true);
        LinearLayout content = new LinearLayout(this);
        content.setOrientation(LinearLayout.VERTICAL);
        FrameLayout gameContainer = new FrameLayout(this);
        gameContainer.addView(gameView, new FrameLayout.LayoutParams(
                FrameLayout.LayoutParams.MATCH_PARENT,
                FrameLayout.LayoutParams.MATCH_PARENT
        ));
        content.addView(gameContainer, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                0,
                1f
        ));
        LinearLayout adContainer = new LinearLayout(this);
        adContainer.setOrientation(LinearLayout.VERTICAL);
        content.addView(adContainer, new LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
        ));
        setContentView(content);
        gameView.requestFocus();
        // The window's DecorView exists only after setContentView(), and the
        // API 30+ insets controller lives on that DecorView.
        enterImmersiveMode();
        launchSecondaryKeypad();
        setupControllerDetection();

        adMobController = new AdMobController(this, adContainer);
        adMobController.start();
        if (incomingIntentState.shouldHandleInitialIntent()) {
            // A restarted process has a new Go runtime. Resume unfinished copies
            // under their original IDs before reopening its launch document.
            if (!restorePendingImports(savedInstanceState)) {
                handleIncomingIntent(getIntent());
            }
        }
    }

    // The frontend hides its on-screen controls while a real controller is
    // attached (RG DS and similar handhelds have built-in buttons), so the
    // host reports the current controller state and keeps it live as devices
    // come and go. A settings toggle in the frontend can override the hide.
    private void setupControllerDetection() {
        inputManager = (InputManager) getSystemService(INPUT_SERVICE);
        if (inputManager == null) {
            return;
        }
        controllerListener = new InputManager.InputDeviceListener() {
            @Override
            public void onInputDeviceAdded(int deviceId) {
                updateControllerState();
            }

            @Override
            public void onInputDeviceRemoved(int deviceId) {
                updateControllerState();
            }

            @Override
            public void onInputDeviceChanged(int deviceId) {
                updateControllerState();
            }
        };
        inputManager.registerInputDeviceListener(controllerListener, null);
        updateControllerState();
    }

    private void updateControllerState() {
        Mobile.setControllerConnected(hasPhysicalController());
    }

    private boolean hasPhysicalController() {
        if (inputManager == null) {
            return false;
        }
        for (int deviceId : inputManager.getInputDeviceIds()) {
            InputDevice device = inputManager.getInputDevice(deviceId);
            if (device == null || device.isVirtual()) {
                continue;
            }
            int sources = device.getSources();
            boolean isGamepad =
                    (sources & InputDevice.SOURCE_GAMEPAD) == InputDevice.SOURCE_GAMEPAD
                            || (sources & InputDevice.SOURCE_JOYSTICK) == InputDevice.SOURCE_JOYSTICK;
            if (isGamepad) {
                return true;
            }
        }
        return false;
    }

    // A dual-screen handset (RG DS and similar) puts the keypad on its second
    // physical panel: the game keeps this Activity's panel, and the keypad is
    // a second Activity of this same process launched onto the other display.
    // The Ebitengine loop only runs while its view is an Activity's content and
    // an app Presentation window is refused on the default panel, so a second
    // Activity - not a Presentation - is the way to drive the other panel.
    // KeypadActivity itself declares the frontend's secondary-keypad mode, so
    // a single panel simply keeps the built-in on-screen deck.
    private void launchSecondaryKeypad() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            // setLaunchDisplayId, and per-display activities, need Android 8.0.
            return;
        }
        Display target = pickOtherDisplay();
        if (target == null) {
            return;
        }
        Log.i(
                "aram-dualscreen",
                "keypad -> display " + target.getDisplayId()
                        + " (game on display " + currentDisplayId() + ")"
        );
        Intent intent = new Intent(this, KeypadActivity.class);
        intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        ActivityOptions options = ActivityOptions.makeBasic();
        options.setLaunchDisplayId(target.getDisplayId());
        startActivity(intent, options.toBundle());
    }

    private Display pickOtherDisplay() {
        DisplayManager manager =
                (DisplayManager) getSystemService(Context.DISPLAY_SERVICE);
        if (manager == null) {
            return null;
        }
        int selfID = currentDisplayId();
        for (Display display : manager.getDisplays()) {
            if (display.getDisplayId() == selfID) {
                continue;
            }
            if (display.getState() != Display.STATE_ON) {
                continue;
            }
            Display.Mode mode = display.getMode();
            if (mode.getPhysicalWidth() < 64 || mode.getPhysicalHeight() < 64) {
                // Skip 1x1 helper/virtual displays some launchers register.
                continue;
            }
            return display;
        }
        return null;
    }

    @SuppressWarnings("deprecation")
    private int currentDisplayId() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            Display display = getDisplay();
            if (display != null) {
                return display.getDisplayId();
            }
        }
        return getWindowManager().getDefaultDisplay().getDisplayId();
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        incomingIntentState.newIntent();
        handleIncomingIntent(intent);
    }

    /**
     * Presents the system document picker for one document kind. A save backup
     * goes through the same picker as a title: it is an ordinary file the user
     * keeps wherever they like, and SAF is the only way the app can read one
     * back in.
     */
    @Override
    public void requestDocument(String kind) {
        String requested = normalizeDocumentKind(kind);
        runOnUiThread(() -> {
            if (isFinishing() || isDestroyed()) {
                Mobile.documentSelectionCanceled();
                return;
            }
            pendingDocumentKind = requested;
            Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT);
            intent.addCategory(Intent.CATEGORY_OPENABLE);
            intent.setType("*/*");
            intent.putExtra(Intent.EXTRA_MIME_TYPES, new String[]{
                    "application/zip",
                    "application/octet-stream"
            });
            intent.addFlags(
                    Intent.FLAG_GRANT_READ_URI_PERMISSION
                            | Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION
            );
            startActivityForResult(intent, REQUEST_DOCUMENT);
        });
    }

    /** Opens a frontend-approved web link in the user's browser. */
    @Override
    public void openURL(String rawURL) throws Exception {
        if (rawURL == null || !rawURL.equals(rawURL.trim())) {
            throw new IOException("the link is empty or contains outer whitespace");
        }
        Uri uri = Uri.parse(rawURL);
        String scheme = uri.getScheme();
        if (scheme == null
                || !("http".equalsIgnoreCase(scheme)
                || "https".equalsIgnoreCase(scheme))
                || uri.isOpaque()
                || uri.getHost() == null
                || uri.getHost().isEmpty()
                || uri.getUserInfo() != null) {
            throw new IOException(
                    "only HTTP(S) links with a host and no credentials can be opened"
            );
        }
        Intent intent = new Intent(Intent.ACTION_VIEW, uri);
        CountDownLatch opened = new CountDownLatch(1);
        IOException[] failure = new IOException[1];
        Runnable open = () -> {
            try {
                if (isFinishing() || isDestroyed()) {
                    throw new IllegalStateException("the activity is not available");
                }
                startActivity(intent);
            } catch (RuntimeException error) {
                failure[0] = new IOException(
                        error.getMessage() == null
                                ? "could not open the link"
                                : error.getMessage(),
                        error
                );
            } finally {
                opened.countDown();
            }
        };
        if (Looper.myLooper() == Looper.getMainLooper()) {
            open.run();
        } else {
            if (!mainHandler.post(open)) {
                throw new IOException("the Android UI thread is not available");
            }
            boolean interrupted = false;
            for (;;) {
                try {
                    opened.await();
                    break;
                } catch (InterruptedException ignored) {
                    // Once the UI action is posted, returning an interruption
                    // as failure could leave the link opening later while the
                    // frontend retains the request and offers a duplicate
                    // retry. Collect the real dispatch result first instead.
                    interrupted = true;
                }
            }
            if (interrupted) {
                Thread.currentThread().interrupt();
            }
        }
        if (failure[0] != null) {
            throw failure[0];
        }
    }

    private static String normalizeDocumentKind(String kind) {
        if (DOCUMENT_KIND_FIRMWARE.equals(kind)
                || DOCUMENT_KIND_SAVE_BACKUP.equals(kind)) {
            return kind;
        }
        return DOCUMENT_KIND_INPUT;
    }

    /**
     * Exports one app-private artifact through Android's create-document UI.
     * The user picks a normal Documents/Downloads/cloud destination, so save
     * backups and debug bundles do not remain trapped below filesDir.
     */
    @Override
    public void shareFile(String path, String mimeType, String title) throws Exception {
        File file = new File(path).getCanonicalFile();
        if (!file.isFile()) {
            throw new IOException("the file to export no longer exists");
        }
        // Reuse the provider's canonical root check even though SAF writes the
        // bytes directly instead of granting another app our private URI.
        ShareProvider.uriFor(this, file);
        String type = mimeType == null || mimeType.isEmpty()
                ? "application/octet-stream"
                : mimeType;
        String name = title == null || title.isEmpty() ? file.getName() : title;
        runOnUiThread(() -> {
            if (isFinishing() || isDestroyed()) {
                return;
            }
            pendingExportPath = file.getAbsolutePath();
            pendingExportTitle = name;
            Intent intent = new Intent(Intent.ACTION_CREATE_DOCUMENT);
            intent.addCategory(Intent.CATEGORY_OPENABLE);
            intent.setType(type);
            intent.putExtra(Intent.EXTRA_TITLE, name);
            intent.addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
            startActivityForResult(intent, REQUEST_EXPORT_DOCUMENT);
        });
    }

    /**
     * Pins a launcher icon for an imported game. The launcher only receives a
     * random identifier; the private file path stays in this app's preferences.
     */
    @Override
    public void pinGameShortcut(String path, String title, byte[] iconPNG) throws Exception {
        File file = new File(path).getCanonicalFile();
        File root = getFilesDir().getCanonicalFile();
        if (!file.getPath().startsWith(root.getPath() + File.separator) || !file.isFile()) {
            throw new IOException("the game is no longer in app-private storage");
        }
        String label = title == null || title.trim().isEmpty()
                ? file.getName() : title.trim();
        runOnUiThread(() -> requestGameShortcut(file, label, iconPNG));
    }

    @TargetApi(Build.VERSION_CODES.O)
    private void requestGameShortcut(File file, String title, byte[] iconPNG) {
        if (isFinishing() || isDestroyed()) {
            return;
        }
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
            Toast.makeText(this, R.string.shortcut_unavailable, Toast.LENGTH_LONG).show();
            return;
        }
        ShortcutManager manager = getSystemService(ShortcutManager.class);
        if (manager == null || !manager.isRequestPinShortcutSupported()) {
            Toast.makeText(this, R.string.shortcut_unavailable, Toast.LENGTH_LONG).show();
            return;
        }
        Icon icon = gameShortcutIcon(iconPNG, manager);
        if (icon == null) {
            Toast.makeText(this, R.string.shortcut_icon_missing, Toast.LENGTH_LONG).show();
            return;
        }

        String id = UUID.randomUUID().toString();
        SharedPreferences preferences = getSharedPreferences(
                GAME_SHORTCUT_PREFERENCES, MODE_PRIVATE
        );
        if (!preferences.edit()
                .putString(id + ".path", file.getAbsolutePath())
                .putString(id + ".title", title)
                .commit()) {
            Toast.makeText(this, R.string.shortcut_request_failed, Toast.LENGTH_LONG).show();
            return;
        }

        Intent launch = new Intent(this, MainActivity.class);
        launch.setAction(ACTION_OPEN_GAME_SHORTCUT);
        launch.putExtra(EXTRA_GAME_SHORTCUT_ID, id);
        launch.addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        ShortcutInfo shortcut = new ShortcutInfo.Builder(this, id)
                .setShortLabel(title)
                .setLongLabel(title)
                .setIcon(icon)
                .setIntent(launch)
                .build();
        try {
            if (!manager.requestPinShortcut(shortcut, null)) {
                preferences.edit().remove(id + ".path").remove(id + ".title").apply();
                Toast.makeText(this, R.string.shortcut_request_failed, Toast.LENGTH_LONG).show();
            }
        } catch (RuntimeException error) {
            preferences.edit().remove(id + ".path").remove(id + ".title").apply();
            Toast.makeText(this, R.string.shortcut_request_failed, Toast.LENGTH_LONG).show();
        }
    }

    @TargetApi(Build.VERSION_CODES.O)
    private Icon gameShortcutIcon(byte[] iconPNG, ShortcutManager manager) {
        if (iconPNG != null && iconPNG.length > 0 && iconPNG.length <= 512 * 1024) {
            BitmapFactory.Options bounds = new BitmapFactory.Options();
            bounds.inJustDecodeBounds = true;
            BitmapFactory.decodeByteArray(iconPNG, 0, iconPNG.length, bounds);
            if (bounds.outWidth > 0 && bounds.outHeight > 0
                    && bounds.outWidth <= 1024 && bounds.outHeight <= 1024) {
                Bitmap bitmap = BitmapFactory.decodeByteArray(
                        iconPNG, 0, iconPNG.length
                );
                if (bitmap != null) {
                    int maxWidth = Math.max(1, manager.getIconMaxWidth());
                    int maxHeight = Math.max(1, manager.getIconMaxHeight());
                    if (bitmap.getWidth() > maxWidth || bitmap.getHeight() > maxHeight) {
                        double scale = Math.min(
                                (double) maxWidth / bitmap.getWidth(),
                                (double) maxHeight / bitmap.getHeight()
                        );
                        bitmap = Bitmap.createScaledBitmap(
                                bitmap,
                                Math.max(1, (int) Math.round(bitmap.getWidth() * scale)),
                                Math.max(1, (int) Math.round(bitmap.getHeight() * scale)),
                                false
                        );
                    }
                    return Icon.createWithBitmap(bitmap);
                }
            }
        }
        return null;
    }

    private void openGameShortcut(Intent intent) {
        String id = intent.getStringExtra(EXTRA_GAME_SHORTCUT_ID);
        if (id == null || id.isEmpty()) {
            return;
        }
        SharedPreferences preferences = getSharedPreferences(
                GAME_SHORTCUT_PREFERENCES, MODE_PRIVATE
        );
        String path = preferences.getString(id + ".path", "");
        String title = preferences.getString(id + ".title", "");
        try {
            File file = new File(path).getCanonicalFile();
            File root = getFilesDir().getCanonicalFile();
            if (file.getPath().startsWith(root.getPath() + File.separator)
                    && file.isFile()) {
                Mobile.openDocument(file.getAbsolutePath(), title);
                return;
            }
        } catch (IOException ignored) {
            // A moved or deleted import should leave the normal launcher open.
        }
        Toast.makeText(this, R.string.shortcut_game_missing, Toast.LENGTH_LONG).show();
    }

    /**
     * Presents the platform text editor for one frontend form field.
     * Ebitengine never raises the soft keyboard for its own surface, so a
     * field such as the issue report form is typed in a native dialog where
     * the system IME - Hangul composition and the clipboard included - is
     * available. Exactly one answer goes back per request.
     */
    @Override
    public void requestTextInput(
            long requestID,
            String label,
            String hint,
            String text
    ) {
        runOnUiThread(() -> {
            if (isFinishing() || isDestroyed()) {
                Mobile.cancelTextInput(requestID);
                return;
            }
            showTextInputDialog(requestID, label, hint, text);
        });
    }

    @Override
    public void requestSearchInput(long id, String hint, String value,
            double left, double top, double width, double height) {
        runOnUiThread(() -> {
            if (isFinishing() || isDestroyed() || !hasWindowFocus()) {
                Mobile.cancelTextInput(id);
                return;
            }
            finishSearch();
            FrameLayout container = (FrameLayout) gameView.getParent();
            EditText editor = new EditText(this) {
                @Override
                public boolean onKeyPreIme(int keyCode, KeyEvent event) {
                    if (keyCode == KeyEvent.KEYCODE_BACK && event.getAction() == KeyEvent.ACTION_UP) {
                        finishSearch();
                        return true;
                    }
                    return super.onKeyPreIme(keyCode, event);
                }
            };
            editor.setSingleLine(true);
            editor.setImeOptions(EditorInfo.IME_ACTION_DONE | EditorInfo.IME_FLAG_NO_EXTRACT_UI);
            editor.setHint(hint);
            editor.setText(value);
            editor.setSelection(editor.length());
            editor.setBackgroundColor(0xff202428);
            editor.setTextColor(0xffeeeeee);
            editor.setHintTextColor(0xffb0b5bb);
            int padding = Math.round(6 * getResources().getDisplayMetrics().density);
            editor.setPadding(padding, 0, padding, 0);
            editor.setTextSize(16);
            searchRequest = id;
            searchEditor = editor;
            FrameLayout.LayoutParams bounds = new FrameLayout.LayoutParams(
                    Math.max(1, (int) Math.round(width * gameView.getWidth())),
                    Math.max(1, (int) Math.round(height * gameView.getHeight())));
            bounds.leftMargin = (int) Math.round(left * gameView.getWidth());
            bounds.topMargin = (int) Math.round(top * gameView.getHeight());
            container.addView(editor, bounds);
            editor.addTextChangedListener(new TextWatcher() {
                @Override public void beforeTextChanged(CharSequence s, int start, int count, int after) {}
                @Override public void afterTextChanged(Editable s) {}
                @Override public void onTextChanged(CharSequence s, int start, int before, int count) {
                    Mobile.updateSearchInput(id, s.toString());
                }
            });
            editor.setOnEditorActionListener((view, action, event) -> {
                if (action == EditorInfo.IME_ACTION_DONE || (event != null
                        && event.getKeyCode() == KeyEvent.KEYCODE_ENTER)) {
                    finishSearch();
                    return true;
                }
                return false;
            });
            if (Build.VERSION.SDK_INT >= 30) {
                editor.setOnApplyWindowInsetsListener(new View.OnApplyWindowInsetsListener() {
                    private boolean keyboardWasVisible;
                    @Override public WindowInsets onApplyWindowInsets(View view, WindowInsets insets) {
                        boolean visible = insets.isVisible(WindowInsets.Type.ime());
                        if (keyboardWasVisible && !visible) {
                            editor.post(() -> dismissSearchInput(id));
                        }
                        keyboardWasVisible = visible;
                        return insets;
                    }
                });
            }
            editor.requestFocus();
            showSoftKeyboard(editor);
        });
    }

    @Override
    public void dismissSearchInput(long id) {
        runOnUiThread(() -> {
            if (searchRequest == id) {
                finishSearch();
            }
        });
    }

    @Override
    public boolean dispatchTouchEvent(MotionEvent event) {
        if (searchEditor != null && event.getActionMasked() == MotionEvent.ACTION_DOWN) {
            Rect bounds = new Rect();
            searchEditor.getGlobalVisibleRect(bounds);
            if (!bounds.contains((int) event.getRawX(), (int) event.getRawY())) {
                finishSearch();
            }
        }
        return super.dispatchTouchEvent(event);
    }

    private void finishSearch() {
        EditText editor = searchEditor;
        if (editor == null) {
            return;
        }
        searchEditor = null;
        Mobile.submitTextInput(searchRequest, editor.getText().toString());
        searchRequest = 0;
        InputMethodManager manager = (InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
        if (manager != null) {
            manager.hideSoftInputFromWindow(editor.getWindowToken(), 0);
        }
        ((FrameLayout) editor.getParent()).removeView(editor);
        gameView.requestFocus();
    }

    private void showTextInputDialog(
            long requestID,
            String label,
            String hint,
            String text
    ) {
        if (textInputDialog != null) {
            // The frontend abandons an older request when it opens another
            // field, so the stale dialog only has to disappear.
            textInputDialog.dismiss();
            textInputDialog = null;
        }

        EditText editor = new EditText(this);
        editor.setSingleLine(true);
        editor.setInputType(InputType.TYPE_CLASS_TEXT);
        editor.setImeOptions(EditorInfo.IME_ACTION_DONE);
        if (hint != null && !hint.isEmpty()) {
            editor.setHint(hint);
        }
        editor.setText(text == null ? "" : text);
        editor.setSelection(editor.getText().length());

        int inset = Math.round(20 * getResources().getDisplayMetrics().density);
        FrameLayout frame = new FrameLayout(this);
        frame.setPadding(inset, inset / 2, inset, 0);
        frame.addView(editor);

        String title = label == null || label.isEmpty()
                ? getString(R.string.text_input_title)
                : label;
        boolean[] answered = {false};
        AlertDialog dialog = new AlertDialog.Builder(this)
                .setTitle(title)
                .setView(frame)
                .setPositiveButton(android.R.string.ok, (target, which) -> {
                    answered[0] = true;
                    Mobile.submitTextInput(
                            requestID,
                            editor.getText().toString()
                    );
                })
                .setNegativeButton(android.R.string.cancel, (target, which) -> {
                    answered[0] = true;
                    Mobile.cancelTextInput(requestID);
                })
                .create();
        dialog.setOnDismissListener(target -> {
            // A back press or a tap outside answers the request too;
            // otherwise the frontend field would wait forever.
            if (!answered[0]) {
                Mobile.cancelTextInput(requestID);
            }
            if (textInputDialog == target) {
                textInputDialog = null;
            }
            restoreGameFocus();
        });
        editor.setOnEditorActionListener((view, actionID, event) -> {
            if (actionID != EditorInfo.IME_ACTION_DONE) {
                return false;
            }
            answered[0] = true;
            Mobile.submitTextInput(requestID, editor.getText().toString());
            dialog.dismiss();
            return true;
        });

        Window window = dialog.getWindow();
        if (window != null) {
            window.setSoftInputMode(
                    WindowManager.LayoutParams.SOFT_INPUT_STATE_ALWAYS_VISIBLE
            );
        }
        dialog.show();
        textInputDialog = dialog;
        editor.requestFocus();
        showSoftKeyboard(editor);
    }

    // The activity runs immersive, and a dialog that takes focus away from a
    // fullscreen window does not always get the keyboard from
    // SOFT_INPUT_STATE_ALWAYS_VISIBLE alone. Asking once more after the
    // window is laid out covers that case.
    private void showSoftKeyboard(EditText editor) {
        InputMethodManager manager =
                (InputMethodManager) getSystemService(INPUT_METHOD_SERVICE);
        if (manager == null) {
            return;
        }
        editor.postDelayed(
                () -> manager.showSoftInput(
                        editor,
                        InputMethodManager.SHOW_IMPLICIT
                ),
                100
        );
    }

    private void restoreGameFocus() {
        if (isFinishing() || isDestroyed()) {
            return;
        }
        enterImmersiveMode();
        if (gameView != null) {
            gameView.requestFocus();
        }
    }

    /**
     * Hands a verified product package to the platform package installer. The
     * work lives in the per-flavor {@link UpdateInstaller}: the sideload build
     * opens the system installer, while the Google Play build refuses, because
     * Google Play delivers updates itself.
     */
    @Override
    public void installPackage(String path) throws Exception {
        UpdateInstaller.install(this, path);
    }

    @Override
    protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == REQUEST_EXPORT_DOCUMENT) {
            if (resultCode == RESULT_OK && data != null && data.getData() != null) {
                File source = new File(pendingExportPath);
                String title = pendingExportTitle;
                exportDocument(source, data.getData(), title);
            }
            pendingExportPath = "";
            pendingExportTitle = "";
            return;
        }
        if (requestCode != REQUEST_DOCUMENT) {
            return;
        }
        if (resultCode != RESULT_OK || data == null || data.getData() == null) {
            Mobile.documentSelectionCanceled();
            return;
        }

        Uri uri = data.getData();
        if ((data.getFlags() & Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION) != 0) {
            try {
                getContentResolver().takePersistableUriPermission(
                        uri,
                        Intent.FLAG_GRANT_READ_URI_PERMISSION
                );
            } catch (SecurityException ignored) {
                // Some providers grant access only for the current Activity.
            }
        }
        importDocument(uri, pendingDocumentKind);
    }

    @Override
    protected void onSaveInstanceState(Bundle outState) {
        outState.putString(STATE_PENDING_DOCUMENT_KIND, pendingDocumentKind);
        outState.putString(STATE_PENDING_EXPORT_PATH, pendingExportPath);
        outState.putString(STATE_PENDING_EXPORT_TITLE, pendingExportTitle);
        outState.putString(STATE_INTENT_PROCESS, PROCESS_ID);
        outState.putString(STATE_INTENT_REQUEST, incomingIntentState.requestId());
        outState.putParcelableArrayList(
                STATE_PENDING_IMPORTS, new ArrayList<>(pendingImports.values())
        );
        super.onSaveInstanceState(outState);
    }

    private boolean restorePendingImports(Bundle savedInstanceState) {
        if (savedInstanceState == null) {
            return false;
        }
        ArrayList<Bundle> requests = savedInstanceState.getParcelableArrayList(STATE_PENDING_IMPORTS);
        if (requests == null) {
            return false;
        }
        PendingImportRecovery recovery = new PendingImportRecovery();
        for (Bundle request : requests) {
            String uri = request.getString("uri");
            String id = request.getString("id");
            if (uri != null && id != null) {
                String kind = normalizeDocumentKind(request.getString("kind"));
                recovery.restore(kind, () -> importDocument(Uri.parse(uri), kind, id));
            }
        }
        if (recovery.canceledBackup()) {
            Mobile.documentSelectionCanceled();
            Toast.makeText(this, R.string.backup_import_interrupted, Toast.LENGTH_LONG).show();
        }
        // Both game and firmware imports open a new session. Replaying the old
        // launch after either one would replace the user's newer picker request.
        return recovery.restoresSession();
    }

    private void exportDocument(File source, Uri destination, String title) {
        Context context = getApplicationContext();
        importExecutor.execute(() -> {
            try {
                try (
                        BufferedInputStream input = new BufferedInputStream(
                                new FileInputStream(source)
                        );
                        OutputStream raw = context.getContentResolver().openOutputStream(
                                destination,
                                "w"
                        );
                        BufferedOutputStream output = raw == null
                                ? null
                                : new BufferedOutputStream(raw)
                ) {
                    if (output == null) {
                        throw new IOException("the document provider returned no output");
                    }
                    byte[] buffer = new byte[64 * 1024];
                    for (int count; (count = input.read(buffer)) != -1; ) {
                        output.write(buffer, 0, count);
                    }
                    output.flush();
                }
                // Providers can fail while closing the stream, too.
                mainHandler.post(() -> Toast.makeText(
                        context,
                        context.getString(R.string.export_succeeded, title),
                        Toast.LENGTH_SHORT
                ).show());
            } catch (IOException | RuntimeException error) {
                String detail = error.getMessage();
                if (detail == null || detail.isEmpty()) {
                    detail = error.getClass().getSimpleName();
                }
                String finalDetail = detail;
                mainHandler.post(() -> Toast.makeText(
                        context,
                        context.getString(R.string.export_failed, finalDetail),
                        Toast.LENGTH_LONG
                ).show());
            }
        });
    }

    @Override
    public void onWindowFocusChanged(boolean hasFocus) {
        super.onWindowFocusChanged(hasFocus);
        if (hasFocus) {
            enterImmersiveMode();
        }
    }

    // The system bars overlay the frontend's own top menu bar, so the game
    // runs fullscreen; an edge swipe reveals the bars transiently.
    private void enterImmersiveMode() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.P) {
            WindowManager.LayoutParams attributes = getWindow().getAttributes();
            attributes.layoutInDisplayCutoutMode =
                    WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
            getWindow().setAttributes(attributes);
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            // Window.getInsetsController() dereferences the DecorView and
            // throws before it is installed; getDecorView() installs it on
            // demand and returns a pending controller until the view attaches.
            WindowInsetsController controller =
                    getWindow().getDecorView().getWindowInsetsController();
            if (controller != null) {
                controller.setSystemBarsBehavior(
                        WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
                );
                controller.hide(WindowInsets.Type.systemBars());
            }
        } else {
            enterLegacyImmersiveMode();
        }
    }

    @SuppressWarnings("deprecation")
    private void enterLegacyImmersiveMode() {
        getWindow().getDecorView().setSystemUiVisibility(
                View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY
                        | View.SYSTEM_UI_FLAG_FULLSCREEN
                        | View.SYSTEM_UI_FLAG_HIDE_NAVIGATION
                        | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN
                        | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
                        | View.SYSTEM_UI_FLAG_LAYOUT_STABLE
        );
    }

    @Override
    protected void onResume() {
        super.onResume();
        configureAudioOutput();
        performanceTuner.setActive(true);
        if (adMobController != null) {
            adMobController.onResume();
        }
        Mobile.audioFocus(false);
        if (gameView != null) {
            gameView.resumeGame();
            gameView.requestFocus();
        }
        Mobile.resume();
        requestAudioFocus();
    }

    @Override
    protected void onPause() {
        finishSearch();
        performanceTuner.setActive(false);
        if (adMobController != null) {
            adMobController.onPause();
        }
        Mobile.audioFocus(false);
        abandonAudioFocus();
        if (gameView != null) {
            gameView.suspendGame();
        }
        // Suspend the output before pause waits for an in-flight frame or save.
        Mobile.pause();
        super.onPause();
    }

    @Override
    protected void onDestroy() {
        if (audioManager != null && audioDeviceCallback != null) {
            audioManager.unregisterAudioDeviceCallback(audioDeviceCallback);
            audioDeviceCallback = null;
        }
        performanceTuner.close();
        Mobile.setPerformanceHost(null);
        if (adMobController != null) {
            adMobController.destroy();
            adMobController = null;
        }
        if (inputManager != null && controllerListener != null) {
            inputManager.unregisterInputDeviceListener(controllerListener);
            controllerListener = null;
        }
        if (textInputDialog != null) {
            textInputDialog.dismiss();
            textInputDialog = null;
        }
        Mobile.setSearchInputHost(null);
        Mobile.setHost(null);
        super.onDestroy();
    }

    @Override
    public void onAudioFocusChange(int focusChange) {
        boolean active = focusChange == AudioManager.AUDIOFOCUS_GAIN;
        Mobile.audioFocus(active);
    }

    private void configureAudioOutput() {
        int rate = 0;
        int frames = 0;
        if (audioManager != null) {
            try {
                rate = Integer.parseInt(audioManager.getProperty(AudioManager.PROPERTY_OUTPUT_SAMPLE_RATE));
                frames = Integer.parseInt(audioManager.getProperty(AudioManager.PROPERTY_OUTPUT_FRAMES_PER_BUFFER));
            } catch (RuntimeException error) {
                Log.w("ARAM-Audio", "output properties unavailable; using portable buffers", error);
            }
        }
        Mobile.configureAudioOutput(rate, frames);
    }

    private void observeAudioOutput() {
        if (audioManager == null) {
            return;
        }
        audioDeviceCallback = new AudioDeviceCallback() {
            @Override
            public void onAudioDevicesAdded(AudioDeviceInfo[] devices) {
                configureAudioOutput();
            }

            @Override
            public void onAudioDevicesRemoved(AudioDeviceInfo[] devices) {
                configureAudioOutput();
            }
        };
        try {
            audioManager.registerAudioDeviceCallback(audioDeviceCallback, mainHandler);
        } catch (RuntimeException error) {
            audioDeviceCallback = null;
            Log.w("ARAM-Audio", "output route observation unavailable", error);
        }
    }

    @Override
    public void frameWorkStarted(long targetNanoseconds, boolean uiPriority) {
        performanceTuner.beginFrame(targetNanoseconds, uiPriority);
    }

    @Override
    public void frameWorkFinished(long actualNanoseconds) {
        performanceTuner.endFrame(actualNanoseconds);
    }

    @Override
    public void prepareAudioThread() {
        performanceTuner.prepareAudioThread();
    }

    private void requestAudioFocus() {
        if (audioManager == null) {
            Mobile.audioFocus(false);
            return;
        }
        int result;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            if (audioFocusRequest == null) {
                AudioAttributes attributes = new AudioAttributes.Builder()
                        .setUsage(AudioAttributes.USAGE_GAME)
                        .setContentType(AudioAttributes.CONTENT_TYPE_MUSIC)
                        .build();
                audioFocusRequest = new AudioFocusRequest.Builder(
                        AudioManager.AUDIOFOCUS_GAIN
                )
                        .setAudioAttributes(attributes)
                        .setOnAudioFocusChangeListener(this)
                        .build();
            }
            result = audioManager.requestAudioFocus(audioFocusRequest);
        } else {
            result = requestLegacyAudioFocus();
        }
        Mobile.audioFocus(result == AudioManager.AUDIOFOCUS_REQUEST_GRANTED);
    }

    private void abandonAudioFocus() {
        if (audioManager == null) {
            return;
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            if (audioFocusRequest != null) {
                audioManager.abandonAudioFocusRequest(audioFocusRequest);
            }
        } else {
            abandonLegacyAudioFocus();
        }
    }

    @SuppressWarnings("deprecation")
    private int requestLegacyAudioFocus() {
        return audioManager.requestAudioFocus(
                this,
                AudioManager.STREAM_MUSIC,
                AudioManager.AUDIOFOCUS_GAIN
        );
    }

    @SuppressWarnings("deprecation")
    private void abandonLegacyAudioFocus() {
        audioManager.abandonAudioFocus(this);
    }

    private void handleIncomingIntent(Intent intent) {
        if (intent == null) {
            return;
        }
        if (ACTION_OPEN_GAME_SHORTCUT.equals(intent.getAction())) {
            openGameShortcut(intent);
            return;
        }
        Uri uri = null;
        if (Intent.ACTION_VIEW.equals(intent.getAction())) {
            uri = intent.getData();
        } else if (Intent.ACTION_SEND.equals(intent.getAction())) {
            Object stream = intent.getParcelableExtra(Intent.EXTRA_STREAM);
            if (stream instanceof Uri) {
                uri = (Uri) stream;
            }
        }
        if (uri != null) {
            if (isRemoteAppLink(uri)) {
                openRemoteAppLink(uri);
            } else {
                importDocument(uri, DOCUMENT_KIND_INPUT, incomingIntentState.requestId());
            }
        }
    }

    private static boolean isRemoteAppLink(Uri uri) {
        String scheme = uri.getScheme();
        if ("aram".equalsIgnoreCase(scheme)) {
            return "open".equalsIgnoreCase(uri.getHost());
        }
        return "https".equalsIgnoreCase(scheme)
                && "aram.mir.sh".equalsIgnoreCase(uri.getHost());
    }

    private void openRemoteAppLink(Uri uri) {
        Context context = getApplicationContext();
        importExecutor.execute(() -> {
            String error = Mobile.openLink(uri.toString());
            if (error == null || error.isEmpty()) {
                return;
            }
            mainHandler.post(() -> Toast.makeText(
                    context,
                    context.getString(R.string.link_open_failed, error),
                    Toast.LENGTH_LONG
            ).show());
        });
    }

    private void importDocument(Uri uri, String kind) {
        importDocument(uri, kind, UUID.randomUUID().toString());
    }

    private void importDocument(Uri uri, String kind, String requestId) {
        String requested = normalizeDocumentKind(kind);
        if (pendingImports.containsKey(requestId)) {
            return;
        }
        Bundle request = new Bundle();
        request.putString("id", requestId);
        request.putString("uri", uri.toString());
        request.putString("kind", requested);
        pendingImports.put(requestId, request);
        Context context = getApplicationContext();
        importExecutor.execute(() -> {
            try {
                PrivateDocumentImport.Result document = copyIntoPrivateStorage(context, uri, requestId);
                mainHandler.post(() -> {
                    pendingImports.remove(requestId);
                    if (DOCUMENT_KIND_FIRMWARE.equals(requested)) {
                        Mobile.openFirmware(
                                document.file.getAbsolutePath(),
                                document.displayName
                        );
                    } else if (DOCUMENT_KIND_SAVE_BACKUP.equals(requested)) {
                        Mobile.openSaveBackup(document.file.getAbsolutePath());
                    } else {
                        Mobile.openDocument(
                                document.file.getAbsolutePath(),
                                document.displayName
                        );
                    }
                });
            } catch (Exception error) {
                mainHandler.post(() -> {
                    pendingImports.remove(requestId);
                    Mobile.documentSelectionCanceled();
                    String detail = error.getMessage();
                    if (detail == null || detail.isEmpty()) {
                        detail = error.getClass().getSimpleName();
                    }
                    Toast.makeText(
                            context,
                            context.getString(R.string.import_failed, detail),
                            Toast.LENGTH_LONG
                    ).show();
                });
            }
        });
    }

    /**
     * Copies a picked document into app-private storage. Each import gets its
     * own folder named by a fresh UUID and keeps the document's real file name
     * inside it, so the copy's base name is still the name the user chose.
     * Prefixing the name with the UUID instead would put that UUID in front of
     * every place a base name stands in for the title - the session label, save
     * backup file names, issue report titles - once anything reopens the title
     * by path alone.
     */
    private static PrivateDocumentImport.Result copyIntoPrivateStorage(
            Context context, Uri uri, String requestId
    ) throws IOException {
        ContentResolver resolver = context.getContentResolver();
        return PrivateDocumentImport.copy(
                new File(context.getFilesDir(), "imports"), requestId,
                new PrivateDocumentImport.Source() {
                    @Override
                    public String displayName() {
                        return queryDisplayName(resolver, uri);
                    }

                    @Override
                    public InputStream open() throws IOException {
                        return resolver.openInputStream(uri);
                    }
                }
        );
    }

    private static String queryDisplayName(ContentResolver resolver, Uri uri) {
        try (
                Cursor cursor = resolver.query(
                        uri,
                        new String[]{OpenableColumns.DISPLAY_NAME},
                        null,
                        null,
                        null
                )
        ) {
            if (cursor != null && cursor.moveToFirst()) {
                int index = cursor.getColumnIndex(OpenableColumns.DISPLAY_NAME);
                if (index >= 0) {
                    String name = cursor.getString(index);
                    if (name != null && !name.isEmpty()) {
                        return name;
                    }
                }
            }
        } catch (RuntimeException ignored) {
            // Fall back to the URI when a provider does not implement query().
        }
        String fallback = uri.getLastPathSegment();
        return fallback == null || fallback.isEmpty() ? "document" : fallback;
    }

    private String deviceLanguageTag() {
        Locale locale;
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.N) {
            LocaleList locales = getResources().getConfiguration().getLocales();
            locale = locales.isEmpty() ? Locale.getDefault() : locales.get(0);
        } else {
            locale = getResources().getConfiguration().locale;
        }
        if (locale == null) {
            return "";
        }
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
            return locale.toLanguageTag();
        }
        String language = locale.getLanguage();
        String country = locale.getCountry();
        if (country == null || country.isEmpty()) {
            return language;
        }
        return language + "-" + country;
    }
}
