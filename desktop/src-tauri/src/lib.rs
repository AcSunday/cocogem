mod env;
mod menu;
mod server;
mod updater;

use std::path::{Path, PathBuf};
use std::time::Duration;

use tauri::webview::{DownloadEvent, NewWindowResponse};
use tauri::{
    AppHandle, LogicalPosition, Manager, RunEvent, TitleBarStyle, WebviewUrl, WebviewWindowBuilder,
    WindowEvent,
};
use tauri_plugin_opener::OpenerExt;
use url::Url;

use crate::server::{is_same_origin, ServerManager};

const MAIN_WINDOW_LABEL: &str = "main";

pub fn run() {
    let app = tauri::Builder::default()
        .plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
            focus_main_window(app);
        }))
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .manage(ServerManager::default())
        .menu(menu::build_menu)
        .on_menu_event(|app, event| match event.id().as_ref() {
            menu::MENU_CHECK_UPDATES => updater::spawn_update_check(app.clone(), true),
            menu::MENU_OPEN_DATA_DIR => {
                if let Some(dir) = env::resolve_data_dir() {
                    let _ = std::fs::create_dir_all(&dir);
                    let _ = app.opener().reveal_item_in_dir(&dir);
                }
            }
            menu::MENU_RELOAD => {
                if let Some(window) = app.get_webview_window(MAIN_WINDOW_LABEL) {
                    let _ = window.eval("window.location.reload()");
                }
            }
            _ => {}
        })
        .setup(|app| {
            let handle = app.handle().clone();
            let window = create_main_window(&handle)?;

            let startup_handle = handle.clone();
            std::thread::spawn(move || {
                let manager = startup_handle.state::<ServerManager>();
                match manager.start(&startup_handle) {
                    Ok(origin) => {
                        let _ = window.navigate(origin);
                        if std::env::var("COCOGEM_DISABLE_AUTO_UPDATE").as_deref() != Ok("1") {
                            let update_handle = startup_handle.clone();
                            std::thread::spawn(move || {
                                std::thread::sleep(Duration::from_secs(5));
                                updater::spawn_update_check(update_handle, false);
                            });
                        }
                    }
                    Err(err) => {
                        eprintln!("[cocogem-desktop] sidecar startup error: {err}");
                        if let Ok(json_msg) = serde_json::to_string(&err) {
                            let _ = window.eval(&format!(
                                "window.__cocogemSetError && window.__cocogemSetError({json_msg});"
                            ));
                        }
                    }
                }
            });
            Ok(())
        })
        .on_window_event(|window, event| {
            #[cfg(target_os = "macos")]
            if let WindowEvent::CloseRequested { api, .. } = event {
                // Keep active multi-agent runs alive in the background when the
                // user closes the window with the red traffic light; Cmd+Q quits.
                let _ = window.hide();
                api.prevent_close();
            }
            #[cfg(not(target_os = "macos"))]
            let _ = (window, event);
        })
        .build(tauri::generate_context!())
        .expect("failed to build Cocogem desktop application");

    app.run(|app_handle, event| match event {
        #[cfg(target_os = "macos")]
        RunEvent::Reopen {
            has_visible_windows,
            ..
        } => {
            if !has_visible_windows {
                focus_main_window(app_handle);
            }
        }
        RunEvent::ExitRequested { .. } | RunEvent::Exit => {
            app_handle.state::<ServerManager>().shutdown();
        }
        _ => {}
    });
}

fn create_main_window(app: &AppHandle) -> tauri::Result<tauri::WebviewWindow> {
    let nav_handle = app.clone();
    let new_win_handle = app.clone();
    let download_handle = app.clone();

    let builder = WebviewWindowBuilder::new(
        app,
        MAIN_WINDOW_LABEL,
        WebviewUrl::App("index.html".into()),
    )
    .title("Cocogem")
    .inner_size(1360.0, 860.0)
    .min_inner_size(960.0, 640.0)
    .resizable(true)
    .fullscreen(false)
    .initialization_script("document.documentElement.dataset.desktopPlatform = 'macos';")
    .on_navigation(move |url| {
        if url.scheme() == "about" || url.scheme() == "tauri" {
            return true;
        }
        if let Some(origin) = nav_handle.state::<ServerManager>().origin() {
            if is_same_origin(url, &origin) {
                return true;
            }
        }
        if matches!(url.scheme(), "http" | "https") {
            let _ = nav_handle.opener().open_url(url.as_str(), None::<&str>);
            return false;
        }
        false
    })
    .on_new_window(move |url, _features| {
        if matches!(url.scheme(), "http" | "https") {
            let _ = new_win_handle.opener().open_url(url.as_str(), None::<&str>);
        }
        NewWindowResponse::Deny
    })
    .on_download(move |_webview, event| {
        match event {
            DownloadEvent::Requested { url, destination } => {
                if let Some(target) = downloads_target_path(&url, destination.as_path()) {
                    *destination = target;
                }
            }
            DownloadEvent::Finished { path, success, .. } => {
                if success {
                    if let Some(saved) = path {
                        let _ = download_handle.opener().reveal_item_in_dir(&saved);
                    }
                }
            }
            _ => {}
        }
        true
    });

    #[cfg(target_os = "macos")]
    let builder = builder
        .title_bar_style(TitleBarStyle::Overlay)
        .hidden_title(true)
        .traffic_light_position(LogicalPosition::new(14.0, 26.0));

    builder.build()
}

fn focus_main_window(app: &AppHandle) {
    if let Some(window) = app.get_webview_window(MAIN_WINDOW_LABEL) {
        let _ = window.show();
        let _ = window.unminimize();
        let _ = window.set_focus();
    }
}

fn downloads_target_path(url: &Url, suggested: &Path) -> Option<PathBuf> {
    let home = std::env::var_os("HOME").map(PathBuf::from)?;
    let downloads_dir = home.join("Downloads");
    let _ = std::fs::create_dir_all(&downloads_dir);
    let raw_name = suggested
        .file_name()
        .and_then(|n| n.to_str())
        .filter(|s| !s.is_empty())
        .or_else(|| {
            url.path_segments()
                .and_then(|segs| segs.last())
                .filter(|s| !s.is_empty())
        })
        .unwrap_or("cocogem-download");
    let safe_name = raw_name
        .replace(['/', '\\', '\0'], "_")
        .trim()
        .to_string();
    let base_name = if safe_name.is_empty() {
        "cocogem-download".to_string()
    } else {
        safe_name
    };
    Some(deduplicate_path(&downloads_dir, &base_name))
}

fn deduplicate_path(dir: &Path, file_name: &str) -> PathBuf {
    let candidate = dir.join(file_name);
    if !candidate.exists() {
        return candidate;
    }
    let path = Path::new(file_name);
    let stem = path
        .file_stem()
        .and_then(|s| s.to_str())
        .unwrap_or(file_name);
    let ext = path.extension().and_then(|e| e.to_str());
    for i in 1..1000 {
        let numbered = match ext {
            Some(ext) if !ext.is_empty() => format!("{stem} ({i}).{ext}"),
            _ => format!("{stem} ({i})"),
        };
        let next = dir.join(numbered);
        if !next.exists() {
            return next;
        }
    }
    candidate
}
