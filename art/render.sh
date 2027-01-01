set -eo pipefail
g++ -std=c++17 -O3 -ffast-math -march=native -fopenmp galaxy.cpp -o galaxy
./galaxy | convert ppm:- -sampling-factor 4:4:4 -quality 96 "$1.jpg"
ls -lh "$1.jpg"
