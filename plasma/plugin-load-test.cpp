#include <QCoreApplication>
#include <QJsonObject>
#include <QPluginLoader>
#include <QDebug>
int main(int argc, char **argv)
{
    QCoreApplication app(argc, argv);
    if (argc != 2) return 2;
    QPluginLoader loader(QString::fromLocal8Bit(argv[1]));
    const auto metadata = loader.metaData().value(QStringLiteral("MetaData")).toObject();
    if (metadata.value(QStringLiteral("X-NetworkManager-Services")).toString() !=
        QStringLiteral("org.freedesktop.NetworkManager.tailscale")) {
        qCritical() << "Incorrect VPN plugin metadata";
        return 1;
    }
    if (!loader.load() || !loader.instance()) {
        qCritical() << loader.errorString();
        return 1;
    }
    return 0;
}
