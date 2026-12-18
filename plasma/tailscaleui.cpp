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
#include <QPointer>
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
    explicit TailscaleWidget(const NetworkManager::VpnSetting::Ptr &s, QWidget *parent, bool allowRename = true)
        : SettingWidget(s ? s : NetworkManager::VpnSetting::Ptr(new NetworkManager::VpnSetting), parent)
        , automaticName(allowRename)
    {
        auto layout = new QFormLayout(this);
        choices = new QComboBox(this);
        choices->setObjectName(QStringLiteral("tailscaleProfile"));
        id = new QLineEdit(this);
        id->setObjectName(QStringLiteral("tailscaleProfileId"));
        note = new QLabel(tr("Sign in using Tailscale first, then select an account here."), this);
        note->setWordWrap(true);
        auto refresh = new QPushButton(tr("Refresh saved accounts"), this);
        layout->addRow(tr("Saved account:"), choices);
        layout->addRow(tr("Profile ID:"), id);
        layout->addRow(refresh);
        layout->addRow(note);
        // KDE's ConnectionEditorTabWidget owns this named line edit. There is
        // no public VPN API for setting the connection name. Look only inside
        // the supplied editor, never in the application's other windows.
        if (allowRename && parent) {
            connectionName = parent->findChild<QLineEdit *>(QStringLiteral("connectionName"));
            if (connectionName) {
                nameEdited = connectionName->isModified();
                connect(connectionName.data(), &QLineEdit::textEdited, this,
                        [this] { nameEdited = true; });
            }
        }
        // Populate before connecting change signals. Loading settings must not
        // mark the connection as edited.
        if (s) loadConfig(s);
        connect(choices, qOverload<int>(&QComboBox::activated), this, [this](int index) {
            selectProfile(index);
        });
        connect(id, &QLineEdit::textChanged, this, [this] { notifyChanged(); });
        connect(refresh, &QPushButton::clicked, this, [this] { refreshProfiles(); });
        // Own exactly one reusable process and one timeout for this editor.
        // Set them up before scheduling any work.
        process = new QProcess(this);
        process->setObjectName(QStringLiteral("tailscaleProfileHelper"));
        timeout = new QTimer(this);
        timeout->setSingleShot(true);
        timeout->setInterval(10000);
        connect(timeout, &QTimer::timeout, process, &QProcess::kill);
        connect(process, &QProcess::errorOccurred, this, [this](QProcess::ProcessError e) {
            if (e == QProcess::FailedToStart) {
                timeout->stop();
                note->setText(tr("Could not start the Tailscale profile helper. Enter an existing profile ID manually."));
            }
        });
        connect(process, qOverload<int, QProcess::ExitStatus>(&QProcess::finished),
                this, [this](int code, QProcess::ExitStatus status) {
            timeout->stop();
            profilesFinished(code, status);
        });
        // Only launch the helper after KDE has finished constructing the editor.
        QTimer::singleShot(0, this, [this] { refreshProfiles(); });
    }

    ~TailscaleWidget() override {
        // This runs before QWidget destroys any of the child controls.
        // QProcess::kill()/waitForFinished() can emit signals synchronously;
        // never allow callbacks to access the editor once teardown begins.
        timeout->stop();
        QObject::disconnect(process, nullptr, this, nullptr);
        if (process->state() != QProcess::NotRunning) {
            process->kill();
            process->waitForFinished(2000);
        }
        delete process;
        process = nullptr;
    }

    void loadConfig(const NetworkManager::Setting::Ptr &s) override {
        auto vpn = s.dynamicCast<NetworkManager::VpnSetting>();
        if (!vpn) return;
        saved = vpn->data();
        if (!saved.value(key).isEmpty())
            automaticName = false; // Preserve names of existing connections.
        const QSignalBlocker blocker(id);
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
    QTimer *timeout = nullptr;
    QPointer<QLineEdit> connectionName;
    bool automaticName = true;
    bool nameEdited = false;

    void notifyChanged() {
        slotWidgetChanged();
        Q_EMIT settingChanged();
    }

    void selectProfile(int index) {
        const auto pid = choices->itemData(index).toString();
        if (!validId(pid)) return;
        {
            // Publish one change after both fields have been updated.
            const QSignalBlocker blocker(id);
            id->setText(pid);
        }
        if (automaticName && !nameEdited && connectionName && !connectionName->isModified()) {
            const auto suggested = choices->itemData(index, Qt::UserRole + 1).toString();
            if (!suggested.isEmpty()) {
                const QSignalBlocker blocker(connectionName.data());
                connectionName->setText(suggested);
            }
        }
        notifyChanged();
    }

    void refreshProfiles() {
        if (process->state() != QProcess::NotRunning) return;
        // Runs as the desktop user, never root. LocalAPI permissions still apply.
        timeout->start();
        process->start(QStringLiteral("@profileHelper@"), {QStringLiteral("--json")});
    }

    void profilesFinished(int code, QProcess::ExitStatus status) {
        QJsonParseError err;
        const auto doc = QJsonDocument::fromJson(process->readAllStandardOutput(), &err);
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
                const auto tailnet = obj.value(QStringLiteral("tailnet")).toString().simplified();
                const auto account = obj.value(QStringLiteral("account")).toString().simplified();
                const auto network = !tailnet.isEmpty() ? tailnet : (!account.isEmpty() ? account : pid);
                QString label = network;
                if (!account.isEmpty() && account != network)
                    label += QStringLiteral(" — ") + account;
                choices->addItem(label, pid);
                choices->setItemData(choices->count() - 1,
                                     QStringLiteral("Tailscale - ") + network,
                                     Qt::UserRole + 1);
            }
            const int match = choices->findData(id->text().trimmed());
            if (match >= 0) choices->setCurrentIndex(match);
            note->setText(choices->count() > 1 ? tr("Select a saved account. Tailscale retains its login and networking settings.")
                                               : tr("No saved accounts. Sign in with Tailscale first."));
        }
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
        // The backend never requests secrets. Do not rename an auth dialog.
        return new TailscaleWidget(s, parent, false);
    }
    QString suggestedFileName(const NetworkManager::ConnectionSettings::Ptr &) const override { return {}; }
};
K_PLUGIN_CLASS_WITH_JSON(TailscaleUiPlugin, "plasmanetworkmanagement_tailscaleui.json")
#include "tailscaleui.moc"
