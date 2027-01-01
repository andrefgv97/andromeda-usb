#include <cmath>
#include <vector>
#include <cstdio>
#include <random>
#include <algorithm>
using namespace std;

constexpr int W=2000,H=550,S=2;
constexpr double PI=3.141592653589793,theta=-.374, cs=cos(theta),sn=sin(theta),X=1440,Y=261;
inline double sq(double a){return a*a;}
inline double clip(double a){return clamp(a,0.,1.);}
inline double blend(double a,double b,double f){return a+f*(b-a);}
inline double smooth(double f){return f*f*(3-2*f);}
inline double edge(double a,double b,double f){return smooth(clip((f-a)/(b-a)));}
inline double gauss(double x){return x*x>16?0:exp(-.5*x*x);}
struct Color{
 double r=0,g=0,b=0;
 Color operator*(double f)const{return {r*f,g*f,b*f};}
 Color operator*(Color f)const{return {r*f.r,g*f.g,b*f.b};}
 Color operator+(Color f)const{return {r+f.r,g+f.g,b+f.b};}
 Color& operator+=(Color f){r+=f.r;g+=f.g;b+=f.b;return *this;}
};
constexpr Color snow={1,.96,.9}, blush={1,.29,.49},cream={1,.62,.35},iris={.28,.11,1},orchid={.94,.09,1},indigo={.11,.10,.88},sky={.07,.46,1},frost={.55,.75,1};
Color mix(Color a,Color b,double t){return a*(1-t)+b*t;}
static Color film[H*S][W*S];
double randomTable[1024*1024];
inline double noise(double x,double y){
 int a=floor(x),b=floor(y);
 double u=smooth(x-a),v=smooth(y-b);
 int a1=(a+1)&1023,b1=((b+1)&1023)<<10;a&=1023;b=(b&1023)<<10;
 return blend(blend(randomTable[b|a],randomTable[b|a1],u),blend(randomTable[b1|a],randomTable[b1|a1],u),v);
}
double cloud(double x,double y,int n=6,double amp=.71){
 double f=0,w=.75;
 for(int k=0;k<n;k++){
  f+=w*noise(x,y);
  double t=x;
  x=1.623*x-1.283*y+14.33;
  y=1.283*t+1.623*y-44.0;
  w*=amp;
 }
 return f;
}
struct Rand{
 mt19937 rng;
 normal_distribution<double> normal{};
 Rand(int i):rng(i){}
 double uni(){return rng()*(1./4294967296.);}
 double gauss(){return normal(rng);}
};
// Orbital density in the inclined disk. Vary pitch and star formation independently of the dust lanes.
struct Disk{
 Color em,dust;
 double stars;
};
Disk disk(double u,double v,Rand &rand){
 double R=hypot(u,v);
 if(R>800)return {{},{1,1,1},0};
 double a=atan2(v,u), ca=cos(a), sa=sin(a);
 double warp=cloud(u/115+100,v/115,5),warp2=cloud(v/80,u/80+32,6);
 double r=R+(.35+.65*edge(40,240,R))*(warp*6+warp2*2.8+14*sin(3*a+.008*R)+11*sin(a-.012*R));
 double phase=a-3.75*log((r+100)/240)+.22*sin(a-.016*r)+.07*warp;
 double arm=pow(.5+.5*cos(2*phase+.06*warp2),5);
 double branch=pow(.5+.5*cos(5*phase+.011*r-.85-.3*warp),7);
 double ring=gauss((r-320+.21*u)/28)+.55*gauss((r-443+.11*u)/30);
 double rad=exp(-R/300)*edge(722,385,r)*edge(0,95,R);
 // Flattened turbulent filaments.
 double ripple=cloud(u/14-54,v/14+51,5);
 double t=r*.005+.06*warp+.005*ripple;
 double ct=cos(t),st=sin(t);
 double j=(u*ct-v*st)/32,k=(v*ct+u*st)/32;
 double f=cloud(j,k,6,.76), g=cloud(k+32,j+122,6);
 double arcp=.073*r-2.0*a+.48*sin(a*4+r*.02)+.13*f;
 double arcs=pow(.5+.5*cos(arcp),4);
 double sf=(.10+1.2*arm+.49*branch+.83*ring+.5*arcs);
 double base=rad*(.52+.6*sf)*exp(.15*g+.17*ripple+.15*f);
 double hot=rad*sf*exp(.93*f+.43*ripple+.39*g)*edge(100,300,R);
 Color band=mix(blush,iris,edge(95,280,r));
 band=mix(band,sky,edge(200,410,r));
 Color light=band*(.51*base)+mix(iris,sky,edge(190,390,R))*(.72*hot);
 light+=orchid*(1.31*hot*pow(clip((g-.85)*.89),2));
 double lane=pow(.5+.5*cos(arcp+1.66),3);
 double grain=exp(.56*ripple+.31*f+.4*g+.1*rand.gauss());
 double ext=(.33+1.3*lane+1.5*branch+.4*ring+.6*arm)*grain*edge(45,190,r)*edge(610,253,r);
 ext*=.85+.16*warp;
 ext=max(0.,ext);
 Color extinction={exp(-.85*ext),exp(-1.12*ext),exp(-1.22*ext)};
 light=light*mix({1,1,1},extinction,.88)+cream*(.012*base*(1-extinction.b));
 return {light,extinction,(hot+.29*base)*(.42+.58*extinction.b)};
}
Color pixel(double x,double y,Rand &rand){
 double dx=x-X,dy=y-Y;
 double u=dx*cs+dy*sn,v=dy*cs-dx*sn;
 double z=cloud(x/235,y/210,7),z2=cloud(x/100+11,y/76-10,7);
 double n=exp(.42*z+.24*z2);
 double pink=clip(.45+.18*z2-.08*z);
 Color c=mix(indigo,orchid,pink)*((.002+.008*gauss(u/640)*gauss(v/260))*n);
 double R=hypot(u,v/.54),r=hypot(u,v/.81);
 c+=mix(indigo,iris,edge(-200,230,v))*(.042*exp(-R/347)*(.7+.3*n));
 c+=mix(sky,iris,edge(-30,30,v))*(.038*gauss(v/105)*gauss(u/400)*(.75+.25*n));
 // Diffuse stellar bulge and warm nuclear star cluster.
 Color core=cream*(2.43*exp(-r/44))+blush*(1.52*exp(-R/86))+snow*(18*exp(-r/16));
 core+=orchid*(.43*exp(-R/147))+iris*(.22*gauss(u/218)*gauss(v/81));
 core+=cream*(1.7*gauss(v/19)*gauss(u/75));
 core=core*exp(.057*rand.gauss());
 double inclination=.237;
 auto d=disk(u,(v+5*sin(.014*u)+u*.006*noise(x*.016,y*.016))/inclination,rand);
 double fore=.1+.84*edge(-31,30,v);
 c+=core*mix({1,1,1},d.dust,fore);
 c+=d.em*exp(.25*rand.gauss()-.03);
 // Unresolved clumps and star clusters.
 if(d.stars>0){
  if(rand.uni()<.16){
    double k=min(76.,.029/pow(.029+rand.uni(),2.29));
    Color cluster=mix(frost,iris,rand.uni());
    if(rand.uni()<.22)cluster=mix(blush,cream,rand.uni());
    c+=cluster*(k*d.stars);
  }
 }
 return c;
}
void flare(double x,double y,double r,Color tint,double peak,double sp=0){
 double l=r*(sp?21:4);
 for(int i=max(0,int((y-l)*S));i<min(H*S,int((y+l)*S+1));i++)
  for(int j=max(0,int((x-l)*S));j<min(W*S,int((x+l)*S+1));j++){
   double u=((j+.5)/S-x)/r,v=((i+.5)/S-y)/r;
   double d=sqrt(u*u+v*v);
   double light=gauss(d);
   if(sp){
    light+=sp*(.006*gauss(d/7)+.065*gauss(d/2.4)+.195*exp(-.28*d)*(gauss(u/.29)+gauss(v/.29)));
   }
   film[i][j]+=tint*(peak*light);
 }
}
void stars(){
 Rand rng(24198);
 for(int j=0;j<9360;j++){
   double x=rng.uni()*W,y=rng.uni()*H;
   double light=min(4.,.016/pow(.020+rng.uni(),1.55));
   double radius=.35+.24*rng.uni()+.16*sqrt(light);
   double t=rng.uni();
   Color tint=t<.6?mix(frost,iris,t*.84):mix(cream,blush,(t-.6)*2.2);
   flare(x,y,radius,tint,light,light>1.4?.36:0);
 }
 for(int i=0;i<27;i++){
   double x=rng.uni()*1150+795,y=rng.uni()*H;
   Color tint=rng.uni()<.3?blush:frost;
   flare(x,y,.81+.64*rng.uni(),tint,1.1+rng.uni()*3.8,.85);
 }
 flare(1008,192,1.64,{.74,.86,1},7,1);
 flare(1757,303,1.32,{.68,.49,1},7,1);
 flare(1380,94,1.06,{1,.73,.56},8,.96);
 flare(1890,393,1.08,{.45,.82,1},6,.94);
}
int main(){
 Rand rand(8448);for(double &a:randomTable)a=rand.gauss();
 #pragma omp parallel for schedule(dynamic)
 for(int i=0;i<H*S;i++){
  Rand r(i+4417);
  for(int j=0;j<W*S;j++) film[i][j]=pixel((j+.5)/S,(i+.5)/S,r);
 }
 stars();
 printf("P6\n%d %d\n255\n",W,H);
 for(int i=0;i<H;i++)for(int j=0;j<W;j++){
  Color c;
  for(int dy=0;dy<S;dy++)for(int dx=0;dx<S;dx++) c+=film[i*S+dy][j*S+dx]*(1./S/S);
  double veil=.145+.855*edge(601,1130,j);
  veil*=1-.92*edge(420,581,i);
  double dither=rand.gauss()*.8;
  auto tone=[&](double e,double bg){return clamp(int(bg+(255-bg)*pow(1.26*e/(1+1.26*e),.631)*veil+dither+.5),0,255);};
  putchar(tone(c.r,11));putchar(tone(c.g,12));putchar(tone(c.b,23));
 }
}
