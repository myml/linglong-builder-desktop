// dtk6 hello world
// 使用 DTK6 (Dtk6Widget) + Qt6 编写的最小可运行示例
#include <DApplication>
#include <DMainWindow>
#include <DLabel>

#include <QtCore/Qt>

DWIDGET_USE_NAMESPACE

int main(int argc, char *argv[])
{
    // DApplication 负责初始化 DTK 风格的应用（包括 dconfig、主题等）
    DApplication app(argc, argv);
    app.setOrganizationName("deepin");
    app.setApplicationName("dtk6-hello");
    app.setApplicationDisplayName("DTK6 Hello World");

    // 主窗口
    DMainWindow window;
    window.setWindowTitle(QStringLiteral("Hello DTK6"));

    // 中央控件
    DLabel *label = new DLabel(QStringLiteral("Hello, DTK6!"));
    label->setAlignment(Qt::AlignCenter);
    window.setCentralWidget(label);
    window.resize(480, 320);
    window.show();

    return app.exec();
}
