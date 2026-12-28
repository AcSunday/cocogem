use tauri::AppHandle;
use tauri_plugin_dialog::{DialogExt, MessageDialogButtons, MessageDialogKind};
use tauri_plugin_updater::UpdaterExt;
use url::Url;

use crate::env;
use crate::server::ServerManager;
use tauri::Manager;

pub fn spawn_update_check(app: AppHandle, interactive: bool) {
    tauri::async_runtime::spawn(async move {
        if let Err(err) = check_for_updates(app.clone(), interactive).await {
            if interactive {
                app.dialog()
                    .message(format!("无法检查或安装更新：\n{err}"))
                    .title("Cocogem 更新")
                    .kind(MessageDialogKind::Error)
                    .blocking_show();
            } else {
                eprintln!("[updater] background check skipped/failed: {err}");
            }
        }
    });
}

async fn check_for_updates(app: AppHandle, interactive: bool) -> Result<(), String> {
    let mut builder = app.updater_builder();
    if let Some(proxy_str) = env::detect_macos_system_proxy() {
        if let Ok(proxy_url) = Url::parse(&proxy_str) {
            builder = builder.proxy(proxy_url);
        }
    }
    let endpoint_override = std::env::var("COCOGEM_UPDATER_ENDPOINT")
        .ok()
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty());
    let is_loopback_test_endpoint = endpoint_override
        .as_deref()
        .is_some_and(|s| s.starts_with("http://127.0.0.1:"));
    if let Some(ref raw) = endpoint_override {
        let endpoint = Url::parse(raw)
            .map_err(|err| format!("Invalid COCOGEM_UPDATER_ENDPOINT: {err}"))?;
        builder = builder
            .endpoints(vec![endpoint])
            .map_err(|err| err.to_string())?;
    }

    let updater = builder.build().map_err(|err| err.to_string())?;
    let Some(update) = updater.check().await.map_err(|err| err.to_string())? else {
        if interactive {
            let version = app.package_info().version.to_string();
            app.dialog()
                .message(format!("当前已是最新版本（v{version}）。"))
                .title("Cocogem 更新")
                .kind(MessageDialogKind::Info)
                .blocking_show();
        }
        return Ok(());
    };

    let auto_confirm_loopback = is_loopback_test_endpoint
        && std::env::var("COCOGEM_UPDATER_AUTO_CONFIRM").as_deref() == Ok("1");
    let confirmed = if auto_confirm_loopback {
        true
    } else {
        let notes = update
            .body
            .as_deref()
            .map(str::trim)
            .filter(|s| !s.is_empty())
            .map(|s| format!("\n\n{s}"))
            .unwrap_or_default();
        app.dialog()
            .message(format!(
                "发现新版本 v{}，是否下载并重启更新？{}",
                update.version, notes
            ))
            .title("发现 Cocogem 新版本")
            .kind(MessageDialogKind::Info)
            .buttons(MessageDialogButtons::OkCancelCustom(
                "下载并重启".to_string(),
                "稍后".to_string(),
            ))
            .blocking_show()
    };

    if !confirmed {
        return Ok(());
    }

    let bytes = update
        .download(|_, _| {}, || {})
        .await
        .map_err(|err| err.to_string())?;

    // Stop cocogem-server cleanly before replacing the .app bundle so SQLite
    // WAL flushes properly and no orphan backend keeps holding the port.
    let manager = app.state::<ServerManager>();
    manager.shutdown();

    if let Err(err) = update.install(bytes) {
        let app_clone = app.clone();
        let _ = std::thread::spawn(move || {
            let _ = app_clone.state::<ServerManager>().start(&app_clone);
        });
        return Err(err.to_string());
    }

    app.restart();
}
