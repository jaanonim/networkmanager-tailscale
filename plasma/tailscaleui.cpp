// SPDX-License-Identifier: GPL-2.0-or-later
// Experimental editor for Plasma 6 releases using VpnUiPlugin/SettingWidget.
#include "vpnuiplugin.h"
#include "settingwidget.h"
#include <KPluginFactory>
#include <NetworkManagerQt/VpnSetting>
#include <QComboBox>
#include <QFormLayout>
#include <QJsonArray>
#include <QJsonDocument>
#include <QJsonObject>
#include <QLabel>
#include <QLineEdit>
#include <QProcess>
#include <QPushButton>
#include <QRegularExpression>
#include <QSignalBlocker>
#include <QTimer>

namespace {
const QString service = QStringLiteral("org.freedesktop.NetworkManager.tailscale");
const QString key = QStringLiteral("profile-id");
bool validId(const QString &id) {
    static const QRegularExpression pattern(QStringLiteral("\\A[A-Za-z0-9][A-Za-z0-9_.-]{0,127}\\z"));
    return id != QStringLiteral("remove") && pattern.match(id).hasMatch();
}
}

class TailscaleWidget : public SettingWidget {
public:
    explicit TailscaleWidget(const NetworkManager::VpnSetting::Ptr &s, QWidget *parent)
        : SettingWidget(s ? s : NetworkManager::VpnSetting::Ptr(new NetworkManager::VpnSetting), parent)
    {
        auto layout = new QFormLayout(this);
        choices = new QComboBox(this);
        id = new QLineEdit(this);
        note = new QLabel(tr("Sign in using Tailscale first, then select an account here."), this);
        note->setWordWrap(true);
        auto refresh = new QPushButton(tr("Refresh saved accounts"), this);
        layout->addRow(tr("Saved account:"), choices);
        layout->addRow(tr("Profile ID:"), id);
        layout->addRow(refresh);
        layout->addRow(note);
        connect(choices, qOverload<int>(&QComboBox::activated), this, [this](int index) {
            if (index >= 0 && validId(choices->itemData(index).toString()))
                id->setText(choices->itemData(index).toString());
        });
        connect(id, &QLineEdit::textChanged, this, [this] { slotWidgetChanged(); });
        connect(refresh, &QPushButton::clicked, this, [this] { refreshProfiles(); });
        watchChangedSetting();
        if (s) loadConfig(s);
        refreshProfiles();
    }

    void loadConfig(const NetworkManager::Setting::Ptr &s) override {
        auto vpn = s.dynamicCast<NetworkManager::VpnSetting>();
        if (!vpn) return;
        saved = vpn->data();
        id->setText(saved.value(key));
    }
    void loadSecrets(const NetworkManager::Setting::Ptr &) override {}
    bool isValid() const override { return validId(id->text().trimmed()); }
    QVariantMap setting() const override {
        NetworkManager::VpnSetting result;
        auto data = saved;
        data.insert(key, id->text().trimmed());
        result.setServiceType(service);
        result.setData(data);
        return result.toMap();
    }

private:
    QComboBox *choices;
    QLineEdit *id;
    QLabel *note;
    NMStringMap saved;
    QProcess *process = nullptr;

    void refreshProfiles() {
        if (process) return;
        process = new QProcess(this);
        auto p = process;
        // Runs as the desktop user, never root. LocalAPI permissions still apply.
        connect(p, &QProcess::errorOccurred, this, [this, p](QProcess::ProcessError e) {
            if (e == QProcess::FailedToStart) {
                note->setText(tr("Could not start the Tailscale profile helper. Enter an existing profile ID manually."));
                process = nullptr;
                p->deleteLater();
            }
        });
        connect(p, qOverload<int, QProcess::ExitStatus>(&QProcess::finished), this,
                [this, p](int code, QProcess::ExitStatus status) {
            QJsonParseError err;
            const auto doc = QJsonDocument::fromJson(p->readAllStandardOutput(), &err);
            if (status != QProcess::NormalExit || code != 0 || err.error != QJsonParseError::NoError || !doc.isArray()) {
                note->setText(tr("Could not list Tailscale accounts. Check Tailscale permissions or enter the ID manually."));
            } else {
                QSignalBlocker blocker(choices);
                choices->clear();
                choices->addItem(tr("Choose an account"), QString());
                for (const auto &value : doc.array()) {
                    const auto obj = value.toObject();
                    const auto pid = obj.value(QStringLiteral("id")).toString();
                    if (!validId(pid)) continue;
                    QString label = obj.value(QStringLiteral("tailnet")).toString();
                    const auto account = obj.value(QStringLiteral("account")).toString();
                    if (!account.isEmpty()) label += QStringLiteral(" — ") + account;
                    if (label.isEmpty()) label = pid;
                    choices->addItem(label, pid);
                }
                const int match = choices->findData(id->text().trimmed());
                if (match >= 0) choices->setCurrentIndex(match);
                note->setText(choices->count() > 1 ? tr("Select a saved account. Tailscale retains its login and networking settings.")
                                                   : tr("No saved accounts. Sign in with Tailscale first."));
            }
            process = nullptr;
            p->deleteLater();
        });
        QTimer::singleShot(10000, p, [p] { if (p->state() != QProcess::NotRunning) p->kill(); });
        p->start(QStringLiteral("@profileHelper@"), {QStringLiteral("--json")});
    }
};

class TailscaleUiPlugin : public VpnUiPlugin {
    Q_OBJECT
public:
    explicit TailscaleUiPlugin(QObject *parent, const QVariantList &) : VpnUiPlugin(parent) {}
    SettingWidget *widget(const NetworkManager::VpnSetting::Ptr &s, QWidget *parent) override {
        return new TailscaleWidget(s, parent);
    }
    SettingWidget *askUser(const NetworkManager::VpnSetting::Ptr &s, const QStringList &, QWidget *parent) override {
        // The backend never requests secrets. Return a valid widget for the interface.
        return new TailscaleWidget(s, parent);
    }
    QString suggestedFileName(const NetworkManager::ConnectionSettings::Ptr &) const override { return {}; }
};
K_PLUGIN_CLASS_WITH_JSON(TailscaleUiPlugin, "plasmanetworkmanagement_tailscaleui.json")
#include "tailscaleui.moc"
