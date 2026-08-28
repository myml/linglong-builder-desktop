cmake_minimum_required(VERSION 3.13)
project(dtk6-hello VERSION 0.1 LANGUAGES CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)
set(CMAKE_AUTOMOC ON)
set(CMAKE_INCLUDE_CURRENT_DIR ON)

# Qt6 基础开发包
find_package(Qt6 REQUIRED COMPONENTS Widgets)
# DTK6 Widget 模块，提供 Dtk6::Widget 目标
find_package(Dtk6Widget REQUIRED)

add_executable(dtk6-hello main.cpp)

target_link_libraries(dtk6-hello PRIVATE
    Dtk6::Widget
    Qt6::Widgets
)
