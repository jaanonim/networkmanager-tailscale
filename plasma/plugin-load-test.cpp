// SPDX-License-Identifier: GPL-2.0-or-later
#include "vpnuiplugin.h"
#include "settingwidget.h"

#include <KPluginFactory>
#include <KPluginMetaData>
#include <NetworkManagerQt/VpnSetting>
#include <QApplication>
#include <QComboBox>
#include <QDebug>
#include <QLineEdit>
#include <QPointer>
#include <QProcess>
#include <QThread>
#include <memory>
#include <cstdio>

namespace {
const auto service = QStringLiteral("org.freedesktop.NetworkManager.tailscale");
const auto profileKey = QStringLiteral("profile-id");

bool check(bool condition, const char *description)
{
    if (!condition)
        qCritical() << description;
    return condition;
}

bool select(QComboBox *box, int index, const QString &pid, const QString &tailnet)
{
    box->addItem(tailnet, pid);
    box->setItemData(index, QStringLiteral("Tailscale - ") + tailnet, Qt::UserRole + 1);
    box->setCurrentIndex(index);
    return QMetaObject::invokeMethod(box, "activated", Qt::DirectConnection, Q_ARG(int, index));
}

bool exercise(VpnUiPlugin *plugin)
{
    QWidget host;
    QLineEdit name(&host);
    name.setObjectName(QStringLiteral("connectionName"));
    name.setText(QStringLiteral("New VPN connection"));

    // Exercise both the null setting and the real VpnSetting passed by KDE.
    {
        std::unique_ptr<SettingWidget> widget(plugin->widget(NetworkManager::VpnSetting::Ptr(), &host));
        if (!check(widget && !widget->isValid(), "Null setting must create an initially invalid editor"))
            return false;
    }

    NetworkManager::VpnSetting::Ptr vpn(new NetworkManager::VpnSetting);
    vpn->setServiceType(service);
    {
        std::unique_ptr<SettingWidget> widget(plugin->widget(vpn, &host));
        if (!check(widget && !widget->isValid(), "Empty profile must create an editor"))
            return false;
        auto *box = widget->findChild<QComboBox *>(QStringLiteral("tailscaleProfile"));
        auto *id = widget->findChild<QLineEdit *>(QStringLiteral("tailscaleProfileId"));
        if (!check(box && id, "Missing form fields"))
            return false;
        // The async helper has not run. Supply deterministic profile rows;
        // no Tailscale daemon or real account is necessary in the Nix sandbox.
        if (!check(select(box, 0, QStringLiteral("test1"), QStringLiteral("homenet")),
                   "Cannot activate first profile")
            || !check(widget->isValid() && id->text() == QStringLiteral("test1"), "Profile not selected")
            || !check(name.text() == QStringLiteral("Tailscale - homenet"), "Missing automatic name"))
            return false;
        if (!check(select(box, 1, QStringLiteral("test2"), QStringLiteral("example.test")),
                   "Cannot activate second profile")
            || !check(name.text() == QStringLiteral("Tailscale - example.test"), "Automatic name did not update"))
            return false;
        NetworkManager::VpnSetting parsed;
        parsed.fromMap(widget->setting());
        if (!check(parsed.serviceType() == service && parsed.data().value(profileKey) == QStringLiteral("test2"),
                   "VPN settings failed round-trip"))
            return false;
        name.setText(QStringLiteral("My custom name"));
        // Simulate user editing rather than a programmatic setText call.
        QMetaObject::invokeMethod(&name, "textEdited", Qt::DirectConnection, Q_ARG(QString, name.text()));
        if (!check(select(box, 2, QStringLiteral("test3"), QStringLiteral("third")),
                   "Cannot activate third profile")
            || !check(name.text() == QStringLiteral("My custom name"), "Manual name overwritten"))
            return false;
    }

    // Existing connections retain their name even if another account is chosen.
    NMStringMap existing;
    existing.insert(profileKey, QStringLiteral("test1"));
    vpn->setData(existing);
    name.setText(QStringLiteral("Existing name"));
    {
        std::unique_ptr<SettingWidget> widget(plugin->widget(vpn, &host));
        if (!check(widget && widget->isValid(), "Existing profile did not load"))
            return false;
        auto *box = widget->findChild<QComboBox *>(QStringLiteral("tailscaleProfile"));
        if (!check(box && select(box, 0, QStringLiteral("test2"), QStringLiteral("another")),
                   "Cannot change existing profile")
            || !check(name.text() == QStringLiteral("Existing name"), "Existing name overwritten"))
            return false;
    }
    // Reproduce the reported teardown: close an editor while its helper is
    // running. Run a deterministic sleeping child instead of contacting a daemon.
    {
        std::unique_ptr<SettingWidget> widget(plugin->widget(vpn, &host));
        if (!check(bool(widget), "Cannot construct editor for teardown test"))
            return false;
        QPointer<QProcess> helper(widget->findChild<QProcess *>(QStringLiteral("tailscaleProfileHelper")));
        if (!check(bool(helper), "Missing profile helper"))
            return false;
        bool finished = false;
        QObject observer;
        QObject::connect(helper.data(), qOverload<int, QProcess::ExitStatus>(&QProcess::finished),
                         &observer, [&finished](int, QProcess::ExitStatus) { finished = true; });
        helper->start(QCoreApplication::applicationFilePath(), {QStringLiteral("--test-helper-sleep")});
        if (!check(helper->waitForStarted(3000) && helper->state() == QProcess::Running,
                   "Could not start deterministic helper"))
            return false;
        widget.reset();
        if (!check(helper.isNull() && finished, "Editor did not stop and dispose its running helper"))
            return false;
    }

    // Exercise the real asynchronous response parser without a Tailscale daemon.
    {
        vpn->setData(NMStringMap());
        std::unique_ptr<SettingWidget> widget(plugin->widget(vpn, &host));
        if (!check(bool(widget), "Cannot construct editor for response test"))
            return false;
        auto *helper = widget->findChild<QProcess *>(QStringLiteral("tailscaleProfileHelper"));
        auto *box = widget->findChild<QComboBox *>(QStringLiteral("tailscaleProfile"));
        if (!check(helper && box, "Missing response test controls"))
            return false;
        helper->start(QCoreApplication::applicationFilePath(), {QStringLiteral("--test-helper-profiles")});
        if (!check(helper->waitForFinished(5000), "Fake helper did not finish")
            || !check(box->count() == 3 && box->itemData(1).toString() == QStringLiteral("test1"),
                      "Helper JSON did not populate the account list")
            || !check(box->itemData(1, Qt::UserRole + 1).toString() == QStringLiteral("Tailscale - homenet"),
                      "Incorrect suggested tailnet name from helper JSON"))
            return false;
    }
    return true;
}
}

int main(int argc, char **argv)
{
    // Child modes intentionally avoid constructing QApplication.
    if (argc == 2 && QByteArray(argv[1]) == "--test-helper-sleep") {
        QThread::sleep(30);
        return 0;
    }
    if (argc == 2 && QByteArray(argv[1]) == "--test-helper-profiles") {
        std::puts(R"([{"id":"test1","tailnet":"homenet","account":"test@example.test"},{"id":"test2","tailnet":"headscale.example.test","account":"test"}])");
        return 0;
    }
    QApplication app(argc, argv);
    if (argc != 2) return 2;
    const KPluginMetaData metadata(QString::fromLocal8Bit(argv[1]));
    if (!check(metadata.value(QStringLiteral("X-NetworkManager-Services")) == service,
               "Incorrect VPN plugin metadata"))
        return 1;
    QObject owner;
    // Use the same typed KPluginFactory path as plasma-nm, not merely dlopen.
    const auto result = KPluginFactory::instantiatePlugin<VpnUiPlugin>(metadata, &owner);
    if (!result) {
        qCritical() << result.errorText;
        return 1;
    }
    return exercise(result.plugin) ? 0 : 1;
}
