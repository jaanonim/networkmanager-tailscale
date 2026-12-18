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
#include <memory>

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
    return true;
}
}

int main(int argc, char **argv)
{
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
